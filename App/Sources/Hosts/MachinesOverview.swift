import AgentsKitCore
import SwiftUI

struct MachinesOverview: View {
    @Environment(AppModel.self) private var model
    @Environment(\.windowFolder) private var windowFolder

    let selection: SidebarItem?
    let openMachine: (MachineRef) -> Void

    private var project: String? {
        guard let windowFolder, case .project(let id) = model.projectWindowKey(of: windowFolder) else { return nil }
        return id
    }

    private var selectedMachine: MachineRef? {
        guard case .machine(let host) = selection else { return nil }
        return host
    }

    var body: some View {
        let host = selectedMachine
        if model.flags.isOn(.machinesMap) {
            // Keep the same scroll view and loaded pages while a machine's details cover them.
            ZStack {
                MachinesTrafficPage(project: project, visible: host == nil, openMachine: openMachine)
                    .id(Scope(project: project, link: model.controlLink.map(ObjectIdentifier.init)))
                    .opacity(host == nil ? 1 : 0)
                    .disabled(host != nil)
                    .accessibilityHidden(host != nil)
                if let host { MachineDestination(host: host) }
            }
        } else if let host {
            MachineDestination(host: host)
        } else {
            MachinesListPage(openMachine: openMachine)
        }
    }

    private struct Scope: Hashable {
        let project: String?
        let link: ObjectIdentifier?
    }
}

private struct MachinesTrafficPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings

    let project: String?
    let visible: Bool
    let openMachine: (MachineRef) -> Void

    @State private var cache = MachinesMapCache()
    @State private var mode = Mode.list
    @State private var onlineOnly = false
    @State private var unavailable = false
    @State private var managing = false
    @State private var problem: String?
    @State private var updating = false
    @State private var request = Request()
    @State private var completedRequest: UUID?

    private enum Mode { case map, list }
    private enum Page { case first, machines, clients }

    private struct Request: Equatable {
        var id = UUID()
        var page = Page.first
    }

    private struct ReadKey: Equatable {
        let request: Request
        let managing: Bool
        let visible: Bool
    }

    var body: some View {
        Group {
            if unavailable {
                if visible { MachinesListPage(openMachine: openMachine) }
            } else if managing {
                VStack(alignment: .leading, spacing: 0) {
                    Button("Back to Machines") { managing = false }
                        .paperLink()
                        .padding([.top, .leading], Paper.Space.xxl)
                    if visible {
                        MachinesListPage { host in
                            managing = false
                            openMachine(host)
                        }
                    }
                }
            } else {
                page
            }
        }
        .task(id: ReadKey(request: request, managing: managing, visible: visible)) {
            guard visible, !managing, !unavailable else {
                updating = false
                return
            }
            let next = request.page
            let filters = MachinesMapQuery.Filters(project: project, state: onlineOnly ? "online" : nil)
            if request.id != completedRequest {
                let id = request.id
                await read(next, filters: filters)
                guard !Task.isCancelled else { return }
                completedRequest = id
            }
            while !Task.isCancelled, !unavailable {
                do { try await Task.sleep(for: .seconds(20)) } catch { return }
                await read(.first, filters: filters)
            }
        }
        .task(id: visible) {
            guard visible else { return }
            cache.expire(at: .now)
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
                cache.expire(at: .now)
            }
        }
        .onChange(of: model.hostNotes.generation) { before, _ in
            if applyHostChanges(to: &cache, since: before) { load(.first) }
        }
        .onChange(of: model.controlPlaneReachable) { load(.first) }
        .onChange(of: managing) { if !managing { load(.first) } }
        .onChange(of: onlineOnly) {
            cache = MachinesMapCache()
            problem = nil
            load(.first)
        }
    }

    private var page: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            HStack {
                Text("Machines").appText(.title)
                Spacer()
                Button("Manage Machines") {
                    managing = true
                    cache = MachinesMapCache()
                }
                .buttonStyle(.paper)
                Button("Refresh") { load(.first) }
                    .buttonStyle(.paper)
                    .disabled(updating)
            }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Paper.Space.l) { choices }
                VStack(alignment: .leading, spacing: Paper.Space.s) { choices }
            }
            if let problem {
                PaneBanner(tone: .failure, "Could not refresh Machines.", detail: problem) {
                    Button("Try Again") { request.id = UUID() }
                        .disabled(updating)
                }
            } else if updating, cache.readAt != nil {
                PaneBanner(tone: .neutral, busy: true, announcement: "Updating Machines") {
                    Text("Updating…")
                } actions: {}
            }
            if cache.rows.isEmpty {
                if cache.readAt != nil {
                    ContentUnavailableView {
                        Label("No machines", icon: "desktopcomputer")
                    } description: {
                        Text("Machines in this scope appear here.")
                    } actions: {
                        Button("Open Machine Settings") {
                            model.settingsPaneAsked = .machines
                            openSettings()
                        }
                        .buttonStyle(.paper)
                    }
                } else if problem == nil {
                    ProgressView("Reading machines…")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    Spacer()
                }
            } else {
                GeometryReader { pane in
                    ScrollView {
                        if mode == .map {
                            MachinesTopology(cache: cache, wide: pane.size.width >= 740, visible: visible,
                                             openMachine: openMachine, showList: { mode = .list },
                                             moreClients: { load(.clients) }, updating: updating)
                        } else {
                            list(wide: pane.size.width >= 680)
                        }
                    }
                }
            }
            Divider()
            HStack {
                if cache.readAt != nil {
                    if mode == .map, !cache.rows.isEmpty {
                        Text("Traffic window: 20 s")
                    } else {
                        Text(cache.rows.count == 1 ? "1 machine loaded" : "\(cache.rows.count) machines loaded")
                    }
                }
                Spacer()
                if let date = cache.readAt { LastUpdateText(read: date) }
            }
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
        }
        .padding(Paper.Space.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private var choices: some View {
        Group {
            Picker("View", selection: $mode) {
                Text("Map").tag(Mode.map)
                Text("List").tag(Mode.list)
            }
            .labelsHidden()
            .pickerStyle(.segmented)
            .fixedSize()
            Picker("Show", selection: $onlineOnly) {
                Text("All machines").tag(false)
                Text("Online machines").tag(true)
            }
            .fixedSize()
        }
    }

    @ViewBuilder private func list(wide: Bool) -> some View {
        LazyVStack(alignment: .leading, spacing: Paper.Space.s) {
            if wide {
                HStack(alignment: .top, spacing: Paper.Space.m) {
                    ForEach(["Machine", "Capacity", "Work", "Traffic"], id: \.self) { title in
                        Text(title).bold().frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                Divider()
            }
            ForEach(cache.rows) { machine in
                let layout = wide ? AnyLayout(HStackLayout(alignment: .top, spacing: Paper.Space.m))
                                  : AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.xs))
                layout {
                    machineIdentity(machine, open: openMachine)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if machine.isOnline {
                        Text(machine.capacityWords).frame(maxWidth: .infinity, alignment: .leading)
                        Text(machine.workWords).frame(maxWidth: .infinity, alignment: .leading)
                        Text(machine.trafficWords).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .appText(.reading)
                Divider()
            }
            if cache.nextMachineCursor != nil {
                Button("Show More Machines") { load(.machines) }
                    .buttonStyle(.paper)
                    .disabled(updating)
            }
        }
    }

    private func load(_ page: Page) { request = Request(page: page) }

    private func read(_ page: Page, filters: MachinesMapQuery.Filters) async {
        let link = model.controlLink
        let generation = model.hostNotes.generation
        updating = true
        defer { if !Task.isCancelled { updating = false } }
        do {
            var updated = cache
            let machinePages = cache.machinePages
            let clientPages = cache.clientPages
            switch page {
            case .first:
                let revision = machinePages == 1 && clientPages == 1 ? cache.revision : nil
                let first = try await fetch(.init(filters: filters, ifRevision: revision))
                guard !Task.isCancelled, link === model.controlLink else { return }
                updated.replace(with: first)
                if first.unchanged != true {
                    for _ in 1..<machinePages {
                        guard let cursor = updated.nextMachineCursor else { break }
                        let more = try await fetch(.init(filters: filters, machineCursor: cursor))
                        if more.control != nil { updated.replace(with: more); break }
                        updated.append(more, machines: true, clients: false)
                    }
                    for _ in 1..<clientPages {
                        guard let cursor = updated.nextClientCursor else { break }
                        let more = try await fetch(.init(filters: filters, clientCursor: cursor))
                        if more.control != nil { updated.replace(with: more); break }
                        updated.append(more, machines: false, clients: true)
                    }
                }
            case .machines, .clients:
                let query = MachinesMapQuery(filters: filters,
                                             machineCursor: page == .machines ? cache.nextMachineCursor : nil,
                                             clientCursor: page == .clients ? cache.nextClientCursor : nil)
                let more = try await fetch(query)
                if more.control != nil {
                    updated.replace(with: more)
                } else {
                    updated.append(more, machines: page == .machines, clients: page == .clients)
                }
            }
            guard !Task.isCancelled, link === model.controlLink else { return }
            _ = applyHostChanges(to: &updated, since: generation)
            updated.expire(at: .now)
            if updated.readAt ?? .distantPast >= cache.readAt ?? .distantPast { cache = updated }
            problem = nil
        } catch let error as JSONRPCError {
            guard !Task.isCancelled, link === model.controlLink else { return }
            if error.isMethodNotFound {
                cache = MachinesMapCache()
                unavailable = true
            } else {
                if error.code == DaemonAPI.Failure.notPermitted { cache = MachinesMapCache() }
                problem = HostProblem.controlRefusal(error)
            }
        } catch {
            guard !Task.isCancelled, link === model.controlLink else { return }
            problem = "The control plane cannot be reached."
        }
    }

    private func applyHostChanges(to snapshot: inout MachinesMapCache, since generation: Int) -> Bool {
        var changed = false
        for row in snapshot.rows {
            guard let state = model.hostNotes.state(of: row.id, after: generation) else { continue }
            if state == "removed" {
                snapshot.remove(row.id)
            } else if state != "online" {
                snapshot.disconnect(row.id, at: .now)
            }
            changed = true
        }
        return changed
    }

    private func fetch(_ query: MachinesMapQuery) async throws -> MachinesMapPage {
        #if DEBUG
        if ControlConfig.walk != nil,
           let path = ProcessInfo.processInfo.environment["AGENTS_WALK_MACHINES_MAP"] {
            let data = try Data(contentsOf: URL(fileURLWithPath: path))
            let pages = try JSONDecoder().decode([String: MachinesMapPage].self, from: data)
            let key = query.machineCursor ?? query.clientCursor ?? (query.filters.state ?? "all")
            guard let page = pages[key] else { throw URLError(.resourceUnavailable) }
            return page
        }
        #endif
        guard let control = model.controlRequests else { throw URLError(.notConnectedToInternet) }
        return try await control.call(DaemonAPI.Method.machinesMap, query, returning: MachinesMapPage.self)
    }
}
