import Foundation

/// The client's cache of machine groups (#7972, data model "Hot reads"): each group by its ID, and
/// each group's members as a list of member IDs, with the members themselves kept once by key. The
/// list (`machineGroups/list`) replaces the groups, a `control/machineGroupChanged` notice updates
/// one, and a group's page (`machineGroups/get`) fills its members. A screen never calls the
/// provider: it reads this, and says "Last update" from `readAt`.
///
/// An edit is optimistic: `edit` changes the cached group at once and gives back what it was, and
/// `restore` puts that back when the control plane refuses the edit.
public struct MachineGroupCache: Equatable, Sendable {
    public private(set) var groups: [String: DaemonAPI.MachineGroupFields] = [:]
    public private(set) var counts: [String: DaemonAPI.MachineGroupCounts] = [:]
    /// Each group's member IDs, in the control plane's order, of the pages read so far.
    public private(set) var memberIDs: [String: [String]] = [:]
    /// The members, by `MachineGroupCache.key(group:member:)`.
    public private(set) var members: [String: DaemonAPI.MachineGroupMember] = [:]
    /// Each group's members by install state, all pages, as its page last read them (#8128).
    public private(set) var installCounts: [String: DaemonAPI.MachineGroupInstallCounts] = [:]
    /// How many members the page's filter matched when it was last read (#8128).
    public private(set) var matched: [String: Int] = [:]
    /// Each group's next page of members; absent when the last page was read.
    public private(set) var next: [String: String] = [:]
    /// When the list was last read here.
    public private(set) var readAt: Date?
    /// When each group's page was last read here.
    public private(set) var groupReadAt: [String: Date] = [:]

    public init() {}

    public static func key(group: String, member: String) -> String { group + "/" + member }

    /// The groups of a provider, by name.
    public func groups(of provider: ProviderID) -> [DaemonAPI.MachineGroupFields] {
        groups.values.filter { $0.provider == provider }
            .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    /// A group's members, in the order read.
    public func members(of group: String) -> [DaemonAPI.MachineGroupMember] {
        (memberIDs[group] ?? []).compactMap { members[Self.key(group: group, member: $0)] }
    }

    /// `machineGroups/list`: every group the person sees. A group not in it is gone.
    public mutating func replace(_ summaries: [DaemonAPI.MachineGroupSummary], at read: Date) {
        let kept = Set(summaries.map(\.group.id))
        for id in groups.keys where !kept.contains(id) { drop(id) }
        for summary in summaries { apply(summary) }
        readAt = read
    }

    /// One group's summary, from the list or a notice. An older revision than the cached one is
    /// let go; a forgotten group goes.
    public mutating func apply(_ summary: DaemonAPI.MachineGroupSummary) {
        if summary.group.forgotten == true {
            drop(summary.group.id)
            return
        }
        if let cached = groups[summary.group.id], cached.rev > summary.group.rev { return }
        groups[summary.group.id] = summary.group
        counts[summary.group.id] = summary.details
    }

    /// A group with a page of its members (`machineGroups/get` or an action's answer). With
    /// `appending`, the page goes after the pages read before; else it is the first page.
    public mutating func apply(_ group: DaemonAPI.MachineGroup, appending: Bool = false, at read: Date) {
        let id = group.group.id
        if group.group.forgotten == true {
            drop(id)
            return
        }
        groups[id] = group.group
        var ids = appending ? (memberIDs[id] ?? []) : []
        if !appending {
            for key in members.keys where key.hasPrefix(id + "/") { members[key] = nil }
        }
        for member in group.details.members {
            if !ids.contains(member.providerID) { ids.append(member.providerID) }
            members[Self.key(group: id, member: member.providerID)] = member
        }
        memberIDs[id] = ids
        next[id] = group.details.next
        if let counts = group.details.installCounts { installCounts[id] = counts }
        if let count = group.details.matched { matched[id] = count }
        groupReadAt[id] = read
    }

    /// Changes the cached group at once; the group as it was, to `restore` on a refusal.
    @discardableResult
    public mutating func edit(_ id: String, _ change: (inout DaemonAPI.MachineGroupFields) -> Void)
        -> DaemonAPI.MachineGroupFields? {
        guard var group = groups[id] else { return nil }
        let before = group
        change(&group)
        groups[id] = group
        return before
    }

    /// Puts back a group as it was before a refused edit.
    public mutating func restore(_ group: DaemonAPI.MachineGroupFields) {
        groups[group.id] = group
    }

    /// Takes a group out: it was removed, or the list no longer has it.
    public mutating func drop(_ id: String) {
        groups[id] = nil
        counts[id] = nil
        next[id] = nil
        installCounts[id] = nil
        matched[id] = nil
        groupReadAt[id] = nil
        for member in memberIDs[id] ?? [] { members[Self.key(group: id, member: member)] = nil }
        memberIDs[id] = nil
    }
}
