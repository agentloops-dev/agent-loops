import AgentsKitCore
import SwiftUI

/// The Machine groups rows on a provider's card (#7972, gate 2 board "Provider and registration"):
/// how many groups are registered, Discover Groups…, and a row for each group that opens its page.
/// Only a provider with the `groups` tools has them, and only with the Machine groups flag on.
struct MachineGroupRows: View {
    let control: ControlSettingsModel
    let provider: DaemonAPI.ProviderSummary
    let open: (String) -> Void
    @State private var discovering = false

    private var groups: MachineGroupsModel { control.machineGroups }

    var body: some View {
        let registered = groups.cache.groups(of: provider.id)
        Divider()
        ControlRow(dot: .none, title: MachineGroupWords.sectionTitle, detail: MachineGroupWords.registeredLine(registered.count)) {
            Button(MachineGroupWords.discover) { discovering = true }
                .buttonStyle(.paper)
                .disabled(!provider.usable)
                .help(provider.usable ? "Lists \(provider.name)’s autoscale pools, to register one." : GroupWords.mayNotUse(provider, groups: control.groups))
        }
        .sheet(isPresented: $discovering) {
            RegisterMachineGroupSheet(groups: groups, provider: provider) { id in
                discovering = false
                if let id { open(id) }
            }
            .paperSheet()
        }
        if registered.isEmpty {
            VStack(spacing: 4) {
                Text(MachineGroupWords.emptyTitle).appText(.supporting).fontWeight(.semibold)
                Text(MachineGroupWords.emptyLine(provider: provider.name)).appText(.supporting).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 16)
        }
        ForEach(registered, id: \.id) { group in
            Divider()
            Button { open(group.id) } label: {
                ControlRow(dot: group.listProblem == nil ? .none : .attention, title: group.name,
                           detail: MachineGroupWords.groupLine(group, counts: groups.cache.counts[group.id])) {
                    Image(icon: "chevron.right").foregroundStyle(.secondary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint("Opens the machine group")
        }
    }
}

/// A machine group's page (#7972, gate 2 boards "Group members", "Install approval" and
/// "Environment and group actions"): its environment and install approval, its members with their
/// provider and install states, Refresh, the scaling history and Remove Group…. It reads the
/// control plane's cache when it opens; "Last update" says when.
struct MachineGroupPage: View {
    @Environment(AppModel.self) private var model
    let control: ControlSettingsModel
    let id: String
    let close: () -> Void

    @State private var sheet: Sheet?
    @State private var stopping = false
    @State private var problem: String?
    @State private var working = false
    /// The member search as typed; the page filters a moment after the typing stops (#8128).
    @State private var search = ""

    enum Sheet: Identifiable {
        case approve, environment, remove, history
        case link(DaemonAPI.MachineGroupMember, [DaemonAPI.ControlMachine])
        var id: String {
            switch self {
            case .approve: "approve"
            case .environment: "environment"
            case .remove: "remove"
            case .history: "history"
            case .link(let member, _): "link-" + member.providerID
            }
        }
    }

    private var groups: MachineGroupsModel { control.machineGroups }
    private var group: DaemonAPI.MachineGroupFields? { groups.cache.groups[id] }
    private var provider: DaemonAPI.ProviderSummary? { group.flatMap { group in control.providers.first { $0.id == group.provider } } }
    private var providerName: String { provider?.name ?? "the provider" }
    private var carrier: String { provider?.machineName ?? "The machine that carries \(providerName)" }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Button { close() } label: {
                Label("\(ControlPage.providers.title) / \(providerName)", icon: "chevron.left")
            }
            .buttonStyle(.link)
            .appText(.supporting)
            if let group {
                content(group)
            } else {
                Text(groups.problem ?? "Loading…").appText(.supporting).foregroundStyle(.secondary)
            }
        }
        .task(id: id) {
            groups.shown = id
            search = groups.filters[id]?.search ?? ""
            await groups.open(id)
        }
        .task(id: search) {
            guard (try? await Task.sleep(for: .milliseconds(300))) != nil else { return }
            var filter = groups.filters[id] ?? .init()
            filter.search = search
            await groups.filter(id, filter)
        }
        .onDisappear {
            if groups.shown == id { groups.shown = nil }
        }
        .sheet(item: $sheet) { sheet in
            if let group {
                sheetView(sheet, group).paperSheet()
            }
        }
        .confirmationDialog(MachineGroupWords.stopTitle(group?.name ?? ""), isPresented: $stopping, titleVisibility: .visible) {
            Button("Stop Installs") { Task { await act { await groups.stopInstall(id) } } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(MachineGroupWords.stopNote)
        }
    }

    @ViewBuilder
    private func content(_ group: DaemonAPI.MachineGroupFields) -> some View {
        let members = groups.cache.members(of: id)
        let failed = members.first { $0.install?.state == "failed" }
        let installs = groups.cache.installCounts[id]
        let failedCount = installs?.failed ?? members.filter { $0.install?.state == "failed" }.count
        let filter = groups.filters[id] ?? .init()
        let listed = groups.cache.counts[id]?.memberCount ?? members.count
        let refreshing = groups.refreshing.contains(id)
        HStack(alignment: .firstTextBaseline) {
            Text(group.name).appText(.title).fontWeight(.semibold)
            Spacer()
            if !refreshing, failedCount == 0, let read = groups.cache.groupReadAt[id] { LastUpdateText(read: read) }
        }
        if refreshing {
            PaneBanner(tone: .neutral, "Refreshing members…")
        }
        if let conflict = groups.conflict, conflict.group == id {
            PaneBanner(tone: .failure, conflict.words,
                       detail: "The change was put back. " + (conflict.asked.map { MachineGroupWords.conflictLine(asked: $0, now: group.environment) } ?? "")) {
                Button("Review Group") { Task { await groups.review(id) } }.buttonStyle(.paper)
            }
        }
        if failedCount > 0, !refreshing {
            PaneBanner(tone: .failure, MachineGroupWords.failedLine(count: failedCount, named: failed)) {
                if filter.install != .failed {
                    Button(MachineGroupWords.showFailed) { show(.failed) }.buttonStyle(.paper)
                }
            }
        }
        if let problem = group.listProblem, !problem.isEmpty {
            PaneBanner(tone: .attention, "Couldn’t list \(providerName)’s members.", detail: problem)
        }
        ControlCard {
            ControlRow(dot: .none, title: MachineGroupWords.title(group.environment),
                       detail: MachineGroupWords.sessionsLine(group.environment)) {
                Button("Environment…") { sheet = .environment }.buttonStyle(.paper).disabled(working)
            }
            Divider()
            ControlRow(dot: .none, title: "Install agentsd",
                       detail: MachineGroupWords.installLine(group.install, approver: approver(group.install))) {
                if group.install == nil {
                    Button("Approve Install…") { sheet = .approve }
                        .buttonStyle(.paperProminent)
                        .disabled(working || !isOwner(group))
                        .help(isOwner(group) ? "" : "Only the person who registered the group approves its install.")
                } else {
                    Button("Stop Installs…") { stopping = true }.buttonStyle(.paper).disabled(working)
                }
            }
        }
        ControlCard {
            ControlRow(dot: .none, title: "Members", detail: MachineGroupWords.membersLine(group, listed: listed, installs: installs)) {
                Button(refreshing ? "Refreshing…" : "Refresh") { Task { await groups.refresh(id) } }
                    .buttonStyle(.paper)
                    .disabled(refreshing)
            }
            Divider()
            if listed > 0 {
                memberFilter(filter, listed: listed)
                Divider()
            }
            if members.isEmpty, !filter.isEmpty {
                VStack(spacing: 8) {
                    Text(MachineGroupWords.noMatches).appText(.supporting).fontWeight(.semibold)
                    Button(MachineGroupWords.clearFilter) { clearFilter() }.buttonStyle(.paper)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 16)
            } else if members.isEmpty {
                VStack(spacing: 4) {
                    Text(MachineGroupWords.noMembers).appText(.supporting).fontWeight(.semibold)
                    Text("\(providerName) lists no members in this pool.").appText(.supporting).foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 16)
            } else {
                memberTable(members, approved: group.install != nil)
            }
            if let failed, let output = failed.install?.failure, !output.isEmpty {
                Divider()
                VStack(alignment: .leading, spacing: 4) {
                    Text("Last install output · \(failed.name)").appText(.fine).foregroundStyle(.secondary)
                    Text(output).appText(.code).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(Paper.well)
            }
            if groups.cache.next[id] != nil {
                Divider()
                Button("Show More") { Task { await groups.more(id) } }
                    .buttonStyle(.link)
                    .padding(12)
            }
        }
        HStack(spacing: 8) {
            if let problem { SheetNote(text: problem) }
            Spacer()
            Button("View Scaling History…") { sheet = .history }.buttonStyle(.paper)
            Button("Remove Group…") { sheet = .remove }.buttonStyle(.paper).disabled(working)
        }
    }

    private static let filterChoices: [DaemonAPI.MachineGroupInstallState?] =
        [nil] + DaemonAPI.MachineGroupInstallState.allCases.map { Optional($0) }

    /// The member filter (#8128): an install state and a name search, read by the control plane.
    private func memberFilter(_ filter: MachineGroupsModel.MemberFilter, listed: Int) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                Picker("Install state", selection: Binding(get: { filter.install }, set: { show($0) })) {
                    ForEach(Self.filterChoices, id: \.self) { state in
                        Text(MachineGroupWords.filterTitle(state)).tag(state)
                    }
                }
                .pickerStyle(.menu)
                .labelsHidden()
                .fixedSize()
                PageSearchField(prompt: MachineGroupWords.searchPrompt, label: MachineGroupWords.searchPrompt,
                                clearLabel: "Clear search", text: $search)
                    .frame(minWidth: 200, maxWidth: 280)
                Spacer(minLength: 0)
            }
            if !filter.isEmpty, let matched = groups.cache.matched[id] {
                Text(MachineGroupWords.matchedLine(matched, of: listed)).foregroundStyle(.secondary)
            }
        }
        .appText(.supporting)
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }

    /// Shows the members in one install state, or every state with nil; the search stays.
    private func show(_ state: DaemonAPI.MachineGroupInstallState?) {
        var filter = groups.filters[id] ?? .init()
        filter.install = state
        filter.search = search
        Task { await groups.filter(id, filter) }
    }

    private func clearFilter() {
        search = ""
        Task { await groups.filter(id, .init()) }
    }

    private func memberTable(_ members: [DaemonAPI.MachineGroupMember], approved: Bool) -> some View {
        // The machines that could match, by name, once for the page, not once for each member.
        let candidates = MachineGroupWords.possibleMatchCandidates(among: control.hosts)
        return Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 0) {
            GridRow {
                Text("Member")
                Text("Provider state")
                Text("Install state")
                Text("Action").frame(maxWidth: .infinity, alignment: .trailing)
            }
            .appText(.fine)
            .fontWeight(.semibold)
            .foregroundStyle(.secondary)
            .padding(.vertical, 8)
            ForEach(members, id: \.providerID) { member in
                Divider().gridCellUnsizedAxes(.horizontal)
                let matches = MachineGroupWords.possibleMatches(member, in: candidates)
                let state = MachineGroupWords.state(of: member, approved: approved, possibleMatch: !matches.isEmpty)
                GridRow {
                    Text(member.name).fontWeight(.semibold).lineLimit(1)
                    Text(MachineGroupWords.providerState(member.state)).foregroundStyle(.secondary)
                    HStack(spacing: 6) {
                        Circle().frame(width: 7, height: 7).foregroundStyle(tint(state).style(or: Paper.tertiary))
                        Text(state.words)
                    }
                    action(member, state: state, matches: matches)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                }
                .appText(.supporting)
                .padding(.vertical, 8)
            }
        }
        .padding(.horizontal, 16)
    }

    @ViewBuilder
    private func action(_ member: DaemonAPI.MachineGroupMember, state: MachineGroupWords.MemberState,
                        matches: [DaemonAPI.ControlMachine]) -> some View {
        switch state {
        case .failed:
            Button("Try Again") { Task { await act { await groups.installAgain(id, member: member.providerID) } } }
                .buttonStyle(.paper).disabled(working)
        case .possibleMatch:
            Button("Link…") { sheet = .link(member, matches) }.buttonStyle(.paper).disabled(working)
        default:
            Text("")
        }
    }

    @ViewBuilder
    private func sheetView(_ sheet: Sheet, _ group: DaemonAPI.MachineGroupFields) -> some View {
        switch sheet {
        case .approve:
            ApproveMachineGroupInstallSheet(groups: groups, group: group, provider: providerName, carrier: carrier,
                                            publicKey: provider?.machineSSHPublicKey,
                                            members: groups.cache.counts[id]?.memberCount ?? 0) { self.sheet = nil }
        case .environment:
            ChangeMachineGroupEnvironmentSheet(groups: groups, group: group) { self.sheet = nil }
        case .remove:
            RemoveMachineGroupSheet(groups: groups, group: group, provider: providerName,
                                    machines: groups.cache.counts[id]?.machineCount ?? 0) { removed in
                self.sheet = nil
                if removed { close() }
            }
        case .history:
            MachineGroupHistorySheet(groups: groups, group: group, provider: providerName) { self.sheet = nil }
        case .link(let member, let matches):
            LinkMachineGroupMemberSheet(groups: groups, group: group, member: member, matches: matches,
                                        provider: providerName) { self.sheet = nil }
        }
    }

    private func act(_ action: () async -> String?) async {
        working = true
        problem = await action()
        working = false
    }

    private func isOwner(_ group: DaemonAPI.MachineGroupFields) -> Bool {
        guard let me = control.status?.person?.id else { return true }
        return group.owner == me
    }

    private func approver(_ install: DaemonAPI.MachineGroupInstallApproval?) -> String? {
        guard let install, let me = control.status?.person?.id, install.approvedBy == me else { return nil }
        return "you"
    }

    private func tint(_ state: MachineGroupWords.MemberState) -> StateTint {
        switch state {
        case .installed, .linked: .vouched
        case .installing, .queued, .possibleMatch: .attention
        case .failed: .failure
        case .awaitingApproval, .notRunning, .noAddress: .none
        }
    }
}
