import AgentsKitCore
import Foundation

/// Machine groups in Settings ▸ Machine Providers (#7972, epic #6840): the cache of the person's
/// groups and their members, and each action of the group's page. Reads come from the control
/// plane's cached records, never a live call to the provider, except Discover, Refresh and the
/// scaling history. An edit changes the cache at once and puts it back when it is refused.
@MainActor
@Observable
final class MachineGroupsModel {
    private(set) var cache = MachineGroupCache()
    /// False on a control plane without `machineGroups/1`: nothing of groups is drawn.
    private(set) var here = false
    /// The groups that a Refresh reads now.
    private(set) var refreshing: Set<String> = []
    /// Why the last read of the list or a group failed; the cache keeps what it last read.
    private(set) var problem: String?
    /// The group whose page is on screen. Only its members are read again when it changes: a
    /// page once opened and closed is not (#8120).
    var shown: String?
    /// The groups whose members are read again now, and those changed again while that read ran.
    private var rereading: Set<String> = []
    private var changedAgain: Set<String> = []
    /// The members each group's page shows (#8128): one install state, a name search, or both.
    /// The control plane filters before it pages, so a filter finds members past the first page.
    private(set) var filters: [String: MemberFilter] = [:]
    /// A refused edit (#7972 "recovery for failed edits"): the group's page says it, with what
    /// was asked, until the person looks at the group again.
    private(set) var conflict: Conflict?

    struct MemberFilter: Equatable {
        var install: DaemonAPI.MachineGroupInstallState?
        var search = ""

        var isEmpty: Bool { install == nil && trimmed.isEmpty }
        var trimmed: String { search.trimmingCharacters(in: .whitespaces) }
    }

    struct Conflict: Equatable {
        var group: String
        var words: String
        var asked: DaemonAPI.MachineEnvironment?
        var at: Date
    }

    private let client: DaemonClient

    init(client: DaemonClient) {
        self.client = client
    }

    /// Whether the control plane has machine groups, from its status.
    func capability(_ capabilities: [String]?) {
        here = capabilities?.contains(Capability.machineGroups1) == true
    }

    // MARK: Reads

    /// `machineGroups/list`: every group, from the control plane's records.
    func load() async {
        guard here else { return }
        do {
            let listed = try await client.call(DaemonAPI.Method.machineGroupsList, DaemonAPI.MachineGroupListQuery(),
                                               returning: [DaemonAPI.MachineGroupSummary].self)
            cache.replace(listed, at: Date())
            problem = nil
        } catch {
            problem = ControlSettingsModel.refusal(error)
        }
    }

    /// The `machineGroups/get` of a page of the group's members, with the group's filter.
    private func query(_ id: String, cursor: String? = nil) -> DaemonAPI.MachineGroupGet {
        let filter = filters[id] ?? MemberFilter()
        return DaemonAPI.MachineGroupGet(id: id, cursor: cursor, install: filter.install,
                                         search: filter.trimmed.isEmpty ? nil : String(filter.trimmed.prefix(64)))
    }

    /// Shows only the members that match (#8128): the first page is read again with the filter.
    func filter(_ id: String, _ filter: MemberFilter) async {
        guard filters[id, default: MemberFilter()] != filter else { return }
        filters[id] = filter.isEmpty ? nil : filter
        await open(id)
    }

    /// A group's page: the group and its first page of members.
    func open(_ id: String) async {
        let asked = query(id)
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsGet, asked,
                                              returning: DaemonAPI.MachineGroup.self)
            // A filter changed while this read ran: the read for the new one keeps the page.
            guard query(id) == asked else { return }
            cache.apply(group, at: Date())
            problem = nil
        } catch {
            problem = ControlSettingsModel.refusal(error)
        }
    }

    /// The next page of a group's members.
    func more(_ id: String) async {
        guard let cursor = cache.next[id] else { return }
        let asked = query(id, cursor: cursor)
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsGet, asked,
                                              returning: DaemonAPI.MachineGroup.self)
            guard query(id, cursor: cursor) == asked, cache.next[id] == cursor else { return }
            cache.apply(group, appending: true, at: Date())
        } catch {
            problem = ControlSettingsModel.refusal(error)
        }
    }

    /// `control/machineGroupChanged`: one group's summary, so the cache updates by ID. An open
    /// group's members are read again when it changed.
    func changed(_ summary: DaemonAPI.MachineGroupSummary) async {
        // A member's install state changes neither the counts nor the list's time, but it
        // writes the group, so its revision says the shown page is stale.
        let id = summary.group.id
        let rev = cache.groups[id]?.rev
        cache.apply(summary)
        if shown == id, rev != summary.group.rev {
            await reread(id)
        }
    }

    /// The shown page's members read again (#8120): as many as were read before, so a page that
    /// showed more keeps its place, and put in the cache at once. An install writes the group
    /// for each member's step, so a change that comes while a read runs gives one more read
    /// after it, not one for each change.
    private func reread(_ id: String) async {
        guard !rereading.contains(id) else {
            changedAgain.insert(id)
            return
        }
        rereading.insert(id)
        defer { rereading.remove(id) }
        repeat {
            changedAgain.remove(id)
            let shownCount = max(cache.memberIDs[id]?.count ?? 0, 1)
            let asked = query(id)
            do {
                var pages = [try await client.call(DaemonAPI.Method.machineGroupsGet, asked,
                                                   returning: DaemonAPI.MachineGroup.self)]
                var count = pages[0].details.members.count
                while count < shownCount, let cursor = pages.last?.details.next {
                    var next = asked
                    next.cursor = cursor
                    let page = try await client.call(DaemonAPI.Method.machineGroupsGet, next,
                                                     returning: DaemonAPI.MachineGroup.self)
                    pages.append(page)
                    count += page.details.members.count
                }
                // The filter changed while this read ran; the read for the new one fills the page.
                guard query(id) == asked else { return }
                var fresh = cache
                let read = Date()
                for (index, page) in pages.enumerated() {
                    fresh.apply(page, appending: index > 0, at: read)
                }
                cache = fresh
                problem = nil
            } catch {
                problem = ControlSettingsModel.refusal(error)
                return
            }
        } while changedAgain.contains(id)
    }

    /// An action's answer: the group and its first page of members, with no filter. A page that
    /// shows a filter reads its own page again.
    private func answered(_ group: DaemonAPI.MachineGroup) async {
        let id = group.group.id
        guard filters[id] != nil else {
            cache.apply(group, at: Date())
            return
        }
        cache.edit(id) { $0 = group.group }
        await open(id)
    }

    /// Refresh: the provider is listed again now, and the page shows what it said.
    func refresh(_ id: String) async {
        refreshing.insert(id)
        defer { refreshing.remove(id) }
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsRefresh, DaemonAPI.MachineGroupRequest(id: id),
                                              returning: DaemonAPI.MachineGroup.self)
            await answered(group)
            problem = nil
        } catch {
            problem = ControlSettingsModel.refusal(error)
        }
    }

    // MARK: Discovery and registration

    func discover(_ provider: ProviderID) async -> Result<DaemonAPI.MachineGroupDiscovery, ControlSettingsModel.WorkspaceRefusal> {
        do {
            return .success(try await client.call(DaemonAPI.Method.machineGroupsDiscover, DaemonAPI.MachineGroupDiscover(provider: provider),
                                                  returning: DaemonAPI.MachineGroupDiscovery.self))
        } catch {
            return .failure(.init(ControlSettingsModel.refusal(error)))
        }
    }

    /// Register Group: the new group's ID, or why not.
    func register(_ request: DaemonAPI.MachineGroupRegister) async -> Result<String, ControlSettingsModel.WorkspaceRefusal> {
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsRegister, request, returning: DaemonAPI.MachineGroup.self)
            cache.apply(group, at: Date())
            await load()
            return .success(group.group.id)
        } catch {
            return .failure(.init(ControlSettingsModel.refusal(error)))
        }
    }

    // MARK: Edits

    /// What a change of environment came to.
    enum EnvironmentOutcome: Equatable {
        case changed
        /// Sessions run on the group's machines: the sheet asks again, with how many stop.
        case running(Int)
        /// The group changed since it was read: the change was put back.
        case conflict
        case refused(String)
    }

    /// Change Environment: at once in the cache; put back when the control plane refuses it.
    func setEnvironment(_ id: String, to environment: DaemonAPI.MachineEnvironment, confirm: Bool) async -> EnvironmentOutcome {
        guard let before = cache.edit(id, { $0.environment = environment }) else { return .refused(MachineGroupWords.changed) }
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsSet,
                                              DaemonAPI.MachineGroupSet(id: id, environment: environment, rev: before.rev,
                                                                        confirmRunning: confirm ? true : nil),
                                              returning: DaemonAPI.MachineGroup.self)
            await answered(group)
            conflict = nil
            return .changed
        } catch let error as JSONRPCError {
            cache.restore(before)
            if let running = error.data?["running"]?.intValue { return .running(running) }
            if error.message == MachineGroupWords.changed {
                conflict = Conflict(group: id, words: error.message, asked: environment, at: Date())
                await open(id)
                return .conflict
            }
            return .refused(HostProblem.controlRefusal(error))
        } catch {
            cache.restore(before)
            return .refused(ControlSettingsModel.refusal(error))
        }
    }

    /// Review Group: the page is read again, and the refusal goes.
    func review(_ id: String) async {
        conflict = nil
        await open(id)
    }

    /// Approve Install: nil once approved, else why not.
    func approveInstall(_ id: String, user: String, port: Int?, newMembers: Bool) async -> String? {
        guard let rev = cache.groups[id]?.rev else { return MachineGroupWords.changed }
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsApproveInstall,
                                              DaemonAPI.MachineGroupApproveInstall(id: id, newMembers: newMembers,
                                                                                   ssh: .init(user: user, port: port), rev: rev),
                                              returning: DaemonAPI.MachineGroup.self)
            await answered(group)
            return nil
        } catch {
            await open(id)
            return ControlSettingsModel.refusal(error)
        }
    }

    /// Stop Installs: at once in the cache; put back when refused.
    func stopInstall(_ id: String) async -> String? {
        guard let before = cache.edit(id, { $0.install = nil }) else { return MachineGroupWords.changed }
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsStopInstall,
                                              DaemonAPI.MachineGroupRevision(id: id, rev: before.rev),
                                              returning: DaemonAPI.MachineGroup.self)
            await answered(group)
            return nil
        } catch {
            cache.restore(before)
            return ControlSettingsModel.refusal(error)
        }
    }

    /// Try Again on a member whose install failed.
    func installAgain(_ id: String, member: String) async -> String? {
        do {
            _ = try await client.call(DaemonAPI.Method.machineGroupsInstallAgain,
                                      DaemonAPI.MachineGroupInstallAgain(id: id, member: member))
            await open(id)
            return nil
        } catch {
            return ControlSettingsModel.refusal(error)
        }
    }

    /// Link Machine: a possible match joins the group as this member.
    func link(_ id: String, member: String, machine: MachineRef) async -> String? {
        do {
            let group = try await client.call(DaemonAPI.Method.machineGroupsLinkMember,
                                              DaemonAPI.MachineGroupLinkMember(id: id, member: member, machine: machine),
                                              returning: DaemonAPI.MachineGroup.self)
            await answered(group)
            return nil
        } catch {
            return ControlSettingsModel.refusal(error)
        }
    }

    /// The pool's scaling history, read live from the provider.
    func history(_ id: String, cursor: String? = nil) async -> Result<DaemonAPI.MachineGroupHistory, ControlSettingsModel.WorkspaceRefusal> {
        do {
            return .success(try await client.call(DaemonAPI.Method.machineGroupsHistory,
                                                  DaemonAPI.MachineGroupHistoryQuery(id: id, cursor: cursor),
                                                  returning: DaemonAPI.MachineGroupHistory.self))
        } catch {
            return .failure(.init(ControlSettingsModel.refusal(error)))
        }
    }

    /// Remove Group: nil once removed, else why not; the list is read again either way.
    func remove(_ id: String, removeMachines: Bool) async -> String? {
        guard let rev = cache.groups[id]?.rev else { return MachineGroupWords.changed }
        do {
            _ = try await client.call(DaemonAPI.Method.machineGroupsRemove,
                                      DaemonAPI.MachineGroupRemove(id: id, removeMachines: removeMachines, rev: rev))
            cache.drop(id)
            await load()
            return nil
        } catch {
            await load()
            return ControlSettingsModel.refusal(error)
        }
    }
}
