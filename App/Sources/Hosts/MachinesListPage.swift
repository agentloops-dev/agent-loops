import AgentsKitCore
import SwiftUI

/// The Machines page (#5567; the web page's is #5285, epic #5281): for a person with many machines.
/// A search, filters with counts (state, provider, OS, version, label), a sort, and a table that
/// loads 50 at a time from `machines/list` (#5283). Select rows (⌘-click, ⇧-click or ⌘A), then
/// Start, Stop or Delete… the selected ones; a double-click or Open opens the machine's page.
/// "Last update" says when this list was read (#5139). A control plane before `machines/2`
/// answers every machine at once, and the page filters them itself. From the Machines header in
/// the sidebar.
struct MachinesListPage: View {
    @Environment(AppModel.self) private var model
    /// The window's folder: a project's window lists and counts only its project (#9461).
    @Environment(\.windowFolder) private var windowFolder
    private let openMachine: (MachineRef) -> Void

    @State private var adding: AddMachineSheet.Step?
    @State private var control: ControlSettingsModel?

    @State private var choice = MachineListChoice()
    @State private var rows: [DaemonAPI.ControlMachine] = []
    @State private var next: String?
    @State private var total = 0
    @State private var counts: DaemonAPI.MachineCounts?
    @State private var readAt: Date?
    @State private var problem: String?
    @State private var failedCursor: String?
    @State private var loading = false
    @State private var picked: Set<MachineRef> = []
    @State private var working = false
    /// The latest read wins: an answer to an older choice is let go.
    @State private var serial = 0
    /// What the last read asked for: a join or a leave alone waits a moment before it reads (#9494).
    @State private var lastKey: ReadKey?
    /// Stop, asked first while sessions work on some of them: the machines and who works there.
    @State private var stopping: (hosts: [MachineRef], names: [String])?
    /// Delete…, asked once the machines said what work on them is not pushed.
    @State private var deleting: (hosts: [MachineRef], question: String)?
    /// The person's machine groups' names by ID; nil from a control plane without them.
    @State private var groupNames: [String: String]?

    private var showsGroups: Bool { groupNames != nil }

    /// The project of the window this page is in; nil in Welcome, which shows every machine.
    private var windowProject: ProjectWindowKey? { windowFolder.map(model.projectWindowKey(of:)) }
    /// The project the list asks for: a project's id; a folder with no project asks for none.
    private var projectID: String? {
        if case .project(let id)? = windowProject { id } else { nil }
    }
    /// The window's folders, on every machine; nil in Welcome.
    private var projectFolders: [FolderKey]? { windowProject.map(model.folders(of:)) }
    init(choice: MachineListChoice = .init(), rows: [DaemonAPI.ControlMachine] = [],
         picked: Set<MachineRef> = [], groupNames: [String: String]? = nil,
         openMachine: @escaping (MachineRef) -> Void) {
        self.openMachine = openMachine
        _choice = State(initialValue: choice)
        _rows = State(initialValue: rows)
        _picked = State(initialValue: picked)
        _groupNames = State(initialValue: groupNames)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            header
            tools
            if !selected.isEmpty { bulkBar }
            if let problem {
                PaneBanner(tone: .failure, "Could not read machines.", detail: problem) {
                    Button(WorkLook.tryAgain) { Task { await read(choice, cursor: failedCursor) } }
                        .disabled(loading)
                }
            }
            if rows.isEmpty, problem == nil, readAt != nil {
                emptyState
            } else {
                GeometryReader { pane in
                    // Seven columns need room for their minimum widths and the table's insets.
                    table(showsIdentityColumns: pane.size.width >= 680)
                }
                .frame(minHeight: 160)
            }
            footer
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        // Typing waits a moment; a chip or a sort reads at once. A machine joining or leaving reads
        // page 1 again, after a moment, so a burst reads once (#9494).
        .task(id: ReadKey(choice: choice, machines: machinesKey, project: projectID)) {
            let key = ReadKey(choice: choice, machines: machinesKey, project: projectID)
            let joinOrLeave = lastKey.map { $0.choice == key.choice && $0.project == key.project } ?? false
            lastKey = key
            if joinOrLeave {
                try? await Task.sleep(for: .milliseconds(500))
            } else if !choice.search.isEmpty {
                try? await Task.sleep(for: .milliseconds(250))
            }
            guard !Task.isCancelled else { return }
            await read(choice)
        }
        // A change of state patches only the rows it touches: the pages Show More loaded stay (#9494).
        .onChange(of: model.hosts.controlRows) { _, known in
            if let patched = MachineListChoice.patched(rows, from: known) { rows = patched }
        }
        .task {
            await readGroups()
            await model.loadMachineProviders()
        }
        .sheet(isPresented: Binding(get: { adding != nil }, set: { if !$0 { adding = nil; control = nil } })) {
            if let adding, let control {
                AddMachineSheet(control: control, start: adding)
                    .task { await control.start() }
                    .onDisappear { control.stop() }
                    .paperSheet()
            }
        }
        // The control plane's level, read again as the page opens (#6591).
        .task(id: model.showsControlPlaneMachine) {
            if model.showsControlPlaneMachine, let control = model.controlRequests { await model.controlCapacity.read(control) }
        }
        // A selected machine that is no longer in the list is let go.
        .onChange(of: rows.map(\.id)) { _, ids in picked.formIntersection(ids) }
        .heldAlert(stopTitle, isPresented: Binding(get: { stopping != nil }, set: { if !$0 { stopping = nil } })) {
            Button("Stop") { if let hosts = stopping?.hosts { Task { await stopConfirmed(hosts) } } }
            Button("Cancel", role: .cancel) {}
        } message: {
            if let names = stopping?.names {
                Text("\(MachineRow.list(names)) \(names.count == 1 ? "is" : "are") working there. Stopping the machines stops them.")
            }
        }
        .heldAlert(MachineBulkActions.deleteTitle(deleting?.hosts.count ?? 0),
                   isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } })) {
            Button("Delete", role: .destructive) { if let hosts = deleting?.hosts { Task { await deleteConfirmed(hosts) } } }
            Button("Cancel", role: .cancel) {}
        } message: {
            if let question = deleting?.question { Text(question) }
        }
    }

    // MARK: Parts

    private var header: some View {
        HStack(alignment: .firstTextBaseline) {
            Text("Machines").appText(.reading)
            Spacer(minLength: 16)
            if model.showsControlPlaneMachine, model.controlCapacity.refreshing {
                PageUpdating()
            }
            if let readAt { LastUpdateText(read: readAt) }
            if ControlConfig.endpoint != nil {
                Menu {
                    Button("New Machine…") { add(.newMachine) }
                    Button("Connect a server…") { add(.server(nil)) }
                    Button("Join by code…") { add(.code) }
                } label: {
                    Image(icon: "plus")
                }
                .accessibilityLabel("Add machine")
            }
        }
    }

    private func add(_ step: AddMachineSheet.Step) {
        guard let endpoint = ControlConfig.endpoint, let control = ControlSettingsModel(endpoint: endpoint) else { return }
        self.control = control
        adding = step
    }

    private var sorts: [MachineListChoice.Sort] {
        if counts?.arch != nil { return MachineListChoice.Sort.allCases }
        return [.name, .state, .lastSeen, .version]
    }

    private var tools: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 12) {
                search
                toolButtons
                Spacer(minLength: 0)
            }
            VStack(alignment: .leading, spacing: 8) {
                search
                toolButtons
            }
        }
    }

    private var search: some View {
        TextField("Search by name, id or label", text: $choice.search)
            .textFieldStyle(.roundedBorder)
            .frame(maxWidth: 320)
            .accessibilityLabel("Search machines")
    }

    private var toolButtons: some View {
        HStack(spacing: 8) {
            Picker("Sort", selection: $choice.sort) {
                ForEach(sorts, id: \.self) { sort in
                    Text(MachineListChoice.title(sort)).tag(sort)
                }
            }
            .fixedSize()
            Menu("Filters") {
                if showsGroups {
                    groupFilters
                    Divider()
                }
                let facets = choice.chips(counts)
                ForEach([MachineListChoice.Filter.os, .arch, .provider, .state, .version], id: \.self) { filter in
                    facetPicker(filter, facets: facets.filter { $0.filter == filter })
                }
                let labels = facets.filter { $0.filter == .labels && isOwnLabel($0.value) }
                if !labels.isEmpty {
                    Menu("Labels") {
                        ForEach(labels) { label in
                            Toggle(label.words, isOn: Binding(get: { label.on }, set: { _ in
                                choice = choice.toggled(.labels, label.value)
                            }))
                        }
                    }
                }
                if choice.narrowed {
                    Divider()
                    Button("Clear Filters") { choice = choice.cleared }
                }
            }
            .fixedSize()
        }
    }

    /// Machine group and Environment (#7972, gate 2 board "Machines filters").
    @ViewBuilder
    private var groupFilters: some View {
        let names = (groupNames ?? [:]).sorted { $0.value.localizedStandardCompare($1.value) == .orderedAscending }
        Picker("Machine group", selection: $choice.group) {
            Text("All machine groups").tag(String?.none)
            ForEach(names, id: \.key) { Text($0.value).tag(Optional($0.key)) }
        }
        Picker("Environment", selection: $choice.environment) {
            Text("All environments").tag(DaemonAPI.MachineEnvironment?.none)
            ForEach(DaemonAPI.MachineEnvironment.allCases, id: \.self) {
                Text(MachineGroupWords.title($0)).tag(Optional($0))
            }
        }
    }

    /// A machine's state, then its environment and group when groups show.
    private func stateLine(_ row: DaemonAPI.ControlMachine) -> String {
        var parts = [MachineListChoice.stateWords(row)]
        if showsGroups {
            parts.append(MachineGroupWords.title(row.environment ?? .development))
            if let group = row.group { parts.append(groupNames?[group] ?? "Machine group") }
        }
        return parts.joined(separator: " · ")
    }

    private func readGroups() async {
        guard let control = model.controlRequests else {
            groupNames = nil
            choice.group = nil
            choice.environment = nil
            return
        }
        do {
            let groups = try await control.call(DaemonAPI.Method.machineGroupsList, DaemonAPI.MachineGroupListQuery(),
                                                returning: [DaemonAPI.MachineGroupSummary].self)
            groupNames = Dictionary(groups.map { ($0.group.id, $0.group.name) }, uniquingKeysWith: { first, _ in first })
        } catch {
            groupNames = nil
        }
    }

    private func facetPicker(_ filter: MachineListChoice.Filter, facets: [MachineListChoice.Chip]) -> some View {
        Picker(filter.title, selection: Binding(get: { choice.value(of: filter) }, set: { value in
            if let value, !choice.isChosen(filter, value) {
                choice = choice.toggled(filter, value)
            } else if value == nil, let previous = choice.value(of: filter) {
                choice = choice.toggled(filter, previous)
            }
        })) {
            Text("Any").tag(String?.none)
            ForEach(facets) { facet in
                Text(facet.words).tag(Optional(facet.value))
            }
        }
        .accessibilityIdentifier("machine-filter-\(filter.rawValue)")
    }

    /// Older control planes include reserved machine properties in their label counts.
    private func isOwnLabel(_ label: String) -> Bool {
        let key = label.split(separator: "=", maxSplits: 1).first?.lowercased() ?? ""
        return !["os", "arch", "provider", "group", "environment"].contains(key)
    }

    private var bulkBar: some View {
        HStack(spacing: 8) {
            Text(MachineBulkActions.selectedWords(selected.count)).fontWeight(.semibold)
            Menu("Actions") { menu(for: picked) }
            Button("Clear Selection") { picked = [] }
                .buttonStyle(.paper)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Actions on the selected machines")
    }

    private func table(showsIdentityColumns: Bool) -> some View {
        Table(shown, selection: $picked) {
            TableColumn("Machine") { row in
                VStack(alignment: .leading, spacing: 2) {
                    Text(name(row)).fontWeight(.semibold).lineLimit(1)
                    if model.runsControlPlane(row.id) {
                        controlLines(row)
                    } else {
                        Text(stateLine(row)).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
            }
            .width(min: 100, ideal: showsIdentityColumns ? 140 : 100)
            if showsIdentityColumns {
                TableColumn("OS") { row in Text(MachineListChoice.osTitle(row.os ?? "unknown")).lineLimit(1) }
                    .width(min: 60, ideal: 60)
                TableColumn("Arch") { row in Text(row.arch ?? "Unknown").lineLimit(1) }
                    .width(min: 60, ideal: 60)
                TableColumn("Provider") { row in
                    Text(row.provider.map(MachineListChoice.providerTitle) ?? row.workspace?.providerName ?? "—")
                        .lineLimit(1)
                }
                .width(min: 65, ideal: 65)
                TableColumn("Labels") { row in Text(row.ownLabels.joined(separator: ", ")).lineLimit(1) }
                    .width(min: 65, ideal: 65)
            }
            TableColumn("Version") { row in Text(MachineListChoice.versionWords(row)).lineLimit(1) }
                .width(min: 80, ideal: showsIdentityColumns ? 100 : 80)
            TableColumn("Working") { row in
                let running = workingCounts(on: row.id).working
                Text(running == 0 ? "—" : "\(running)").monospacedDigit().lineLimit(1).frame(maxWidth: .infinity, alignment: .trailing)
            }
            .width(min: 50, ideal: 50)
        }
        .contextMenu(forSelectionType: MachineRef.self) { ids in
            menu(for: ids)
        } primaryAction: { ids in
            if let id = ids.first, ids.count == 1 { openMachine(id) }
        }
        .overlay {
            if rows.isEmpty, problem == nil, readAt == nil {
                VStack(alignment: .leading) { WorkPlaceholderRows() }
                    .padding()
            }
        }
        .accessibilityLabel("Machines")
    }

    /// No rows once read: drawn in the table's place, not over it, so no table stripes cross the words and
    /// VoiceOver reads them and their actions (#8387).
    private var emptyState: some View {
        ContentUnavailableView(choice.narrowed ? "No machines match" : "No machines", icon: "desktopcomputer") {
            // At most one action (#8775).
            if choice.narrowed {
                Button("Clear Filters") { choice = choice.cleared }
            } else {
                Button(AddMachine.Words.menuItem) { add(.newMachine) }
                    .disabled(ControlConfig.endpoint == nil)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 160, maxHeight: .infinity)
    }

    @ViewBuilder
    private func menu(for ids: Set<MachineRef>) -> some View {
        let chosen = rows.filter { ids.contains($0.id) }
        let actions = MachineBulkActions(chosen)
        if chosen.count == 1, let only = chosen.first {
            Button("Open") { openMachine(only.id) }
            Divider()
        }
        Button(MachineBulkActions.label("Start", reached: actions.start.count, selected: chosen.count)) {
            Task { await start(actions.start.map(\.id)) }
        }
        .disabled(working || actions.start.isEmpty)
        Button(MachineBulkActions.label("Stop", reached: actions.stop.count, selected: chosen.count)) {
            Task { await stop(actions.stop.map(\.id)) }
        }
        .disabled(working || actions.stop.isEmpty)
        Divider()
        Button(MachineBulkActions.label("Delete…", reached: actions.delete.count, selected: chosen.count)) {
            Task { await askDelete(actions.delete) }
        }
        .disabled(working || actions.delete.isEmpty)
    }

    private var footer: some View {
        HStack(spacing: 6) {
            Text(MachineListChoice.countWords(shown: rows.count, total: total))
            if let next {
                Text("·")
                Button(MachineListChoice.showMoreWords(shown: rows.count, total: total)) {
                    Task { await read(choice, cursor: next) }
                }
                .paperLink()
                .disabled(loading)
            }
        }
        .appText(.fine)
        .foregroundStyle(.secondary)
    }

    // MARK: State

    private struct ReadKey: Equatable {
        var choice: MachineListChoice
        var machines: String
        var project: String?
    }

    /// Each machine, so a join or a leave reads the list again; a change of state patches its row (#9494).
    private var machinesKey: String {
        model.hosts.controlRows.keys.map(\.rawValue).sorted().joined(separator: ",")
    }

    private var selected: [DaemonAPI.ControlMachine] { rows.filter { picked.contains($0.id) } }

    /// The rows as drawn: the control plane's machines first, for an admin (#6591).
    private var shown: [DaemonAPI.ControlMachine] {
        model.showsControlPlaneMachine ? ControlPlaneMachine.first(rows) : rows
    }

    /// Under a machine that runs the control plane (#6591): where it is, then its level in the
    /// level's tint, as a host's capacity (#4748).
    @ViewBuilder
    private func controlLines(_ row: DaemonAPI.ControlMachine) -> some View {
        let look = model.controlPlaneLook(row.id)
        let none = model.controlCapacity.noReadingWords
        Text(ControlPlaneMachine.controlOnly(row) ? ControlPlanePage.meta(row, among: model.controlPlaneHosts ?? rows) : "Runs the control plane \u{00B7} \(MachineListChoice.stateWords(row))")
            .appText(.fine).foregroundStyle(.secondary).lineLimit(1)
        HStack(spacing: 5) {
            Circle().fill((look?.level == .ok ? StateTint.vouched : MachinePage.tint(look?.level)).style(or: .secondary))
                .frame(width: 7, height: 7)
                .accessibilityHidden(true)
            // The whole line when it fits, else the level and its main figure (#7366).
            ViewThatFits(in: .horizontal) {
                Text(look == nil ? none.line : ControlPlaneMachine.rowLine(look))
                Text(look == nil ? none.line : ControlPlaneMachine.shortRowLine(look))
            }
            .foregroundStyle(look.map { MachinePage.tint($0.level) }?.style(or: .secondary) ?? AnyShapeStyle(.secondary))
        }
        .appText(.fine)
        .monospacedDigit()
        .lineLimit(1)
        .help(look == nil ? none.detail : ControlPlaneMachine.rowHelp(look))
    }

    private var stopTitle: String {
        let count = stopping?.hosts.count ?? 0
        return count == 1 ? "Stop 1 machine?" : "Stop \(count) machines?"
    }

    private func name(_ row: DaemonAPI.ControlMachine) -> String {
        // A control-only machine that runs no copy is not the control plane yet (#7393).
        if model.runsControlPlane(row.id), ControlPlaneMachine.controlOnly(row) {
            return ControlPlaneMachine.title(row, among: model.controlPlaneHosts ?? rows)
        }
        return row.id == .mac ? "This Mac" : row.name
    }

    /// A machine's sessions that work and wait: in a project's window, the project's alone (#9461).
    private func workingCounts(on host: MachineRef) -> MachineSessionCounts {
        if let projectFolders { model.work.sessionCounts(on: host, in: projectFolders) } else { model.work.sessionCounts(on: host) }
    }

    // MARK: Reading

    private func read(_ asked: MachineListChoice, cursor: String? = nil) async {
        serial += 1
        let mine = serial
        guard let control = model.controlRequests else {
            loading = false
            failedCursor = cursor
            problem = "The control plane cannot be reached."
            return
        }
        loading = true
        defer { if mine == serial { loading = false } }
        do {
            let answer = try await control.call(DaemonAPI.Method.hostsList, asked.query(cursor: cursor, project: projectID))
            guard mine == serial, !Task.isCancelled else { return }
            if answer.arrayValue != nil {
                // A control plane before machines/2: every machine, filtered and cut here.
                var all = try answer.decode([DaemonAPI.ControlMachine].self)
                // It knows no project (#9461): the project's machines are its folders' machines.
                if projectID != nil, let folders = projectFolders {
                    let hosts = Set(folders.map(\.host))
                    all.removeAll { !hosts.contains($0.id) }
                }
                let shown = asked.filtered(all)
                let from = cursor.flatMap(Int.init) ?? 0
                let upTo = min(shown.count, from + MachineListChoice.pageSize)
                rows = Array(shown.prefix(upTo))
                next = shown.count > upTo ? String(upTo) : nil
                total = shown.count
                counts = MachineListChoice.counts(of: all)
            } else {
                let page = try answer.decode(DaemonAPI.MachineList.self)
                rows = cursor == nil ? page.machines : rows + page.machines
                next = page.next
                total = page.total
                counts = page.counts
            }
            readAt = Date()
            problem = nil
        } catch let error as JSONRPCError {
            if mine == serial, !Task.isCancelled {
                failedCursor = cursor
                problem = HostProblem.controlRefusal(error)
            }
        } catch {
            if mine == serial, !Task.isCancelled {
                failedCursor = cursor
                problem = "The control plane cannot be reached."
            }
        }
    }

    private func afterwards() async {
        picked = []
        working = false
        await read(choice)
    }

    // MARK: Actions

    private func start(_ hosts: [MachineRef]) async {
        working = true
        await withTaskGroup(of: Void.self) { group in
            for host in hosts { group.addTask { await model.startHost(host) } }
        }
        await afterwards()
    }

    /// Stop asks once, for all of them, when sessions work on some: the control plane says who.
    private func stop(_ hosts: [MachineRef]) async {
        working = true
        var asked: [MachineRef] = []
        var names: [String] = []
        for host in hosts {
            if let working = await model.stopHost(host) {
                asked.append(host)
                names += working
            }
        }
        if !asked.isEmpty { stopping = (asked, names) }
        await afterwards()
    }

    private func stopConfirmed(_ hosts: [MachineRef]) async {
        working = true
        for host in hosts { _ = await model.stopHost(host, confirmed: true) }
        await afterwards()
    }

    /// Delete lists the unpushed work of every machine first, as Delete on one machine does (#3979).
    private func askDelete(_ machines: [DaemonAPI.ControlMachine]) async {
        working = true
        var previews: [(name: String, preview: DaemonAPI.StartedMachinePreview?)] = []
        for machine in machines { previews.append((name(machine), await model.deletePreview(machine.id))) }
        working = false
        deleting = (machines.map(\.id), MachineBulkActions.deleteQuestion(machines.map(name), unpushed: MachineBulkActions.unpushed(previews)))
    }

    private func deleteConfirmed(_ hosts: [MachineRef]) async {
        working = true
        for host in hosts { await model.deleteMachine(host) }
        await afterwards()
    }
}
