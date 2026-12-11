import Foundation
import Observation

/// The sidebar's groups (#3278, spec 3273): one per project, not per folder. The folders of
/// one project, on every machine, are one group; a folder in no project is a group alone.
/// A project with one folder looks as that folder did before: the same row, the same name.
///
/// Worked out here once for the window and the Remote; the web page's `projectGroups`
/// (`Web/src/model/sidebar.ts`) is the same.
public enum SidebarProjects {
    /// One group of the sidebar: a project's folders, the main one first.
    public struct Group: Identifiable, Equatable, Sendable {
        /// The folder the group's row stands for: the one on this machine, or the first in
        /// the sidebar's order. Its fold, menu, pages and workflows are the group's.
        public let main: DaemonAPI.FolderSummary
        /// The project's other folders, in the sidebar's order. Their live sessions are
        /// listed in the group with the main folder's.
        public let others: [DaemonAPI.FolderSummary]

        public var id: FolderKey { main.key }
        /// Every folder of the group, the main one first.
        public var folders: [DaemonAPI.FolderSummary] { [main] + others }
        /// Whether its folders are on more than one machine: only then does a session's
        /// row say its machine.
        public var spansMachines: Bool { others.contains { $0.host != main.host } }
        public var otherKeys: [FolderKey] { others.map(\.key) }

        public init(main: DaemonAPI.FolderSummary, others: [DaemonAPI.FolderSummary] = []) {
            self.main = main
            self.others = others
        }

        /// Whether `a` and `b` are the same but for what each line a session writes
        /// changes in a folder's summary (#9062, `FolderSummary.sameShape`).
        public static func sameShape(_ a: Group?, _ b: Group?) -> Bool {
            guard let a, let b else { return a == nil && b == nil }
            return a.main.sameShape(b.main) && a.others.count == b.others.count
                && zip(a.others, b.others).allSatisfy { $0.sameShape($1) }
        }

        /// Whether `key` is one of the group's folders.
        public func holds(_ key: FolderKey) -> Bool {
            folders.contains { $0.host == key.host && $0.folder.folder.standardizedFileURL == key.folder.standardizedFileURL }
        }
    }

    /// `ordered` in `SidebarOrder.folders`' order, gathered by project. Each group stands where
    /// its first folder stands, so the pinned stay first and, in each of the two, the
    /// projects with a folder on this machine come first, as the folders did. `here` is this
    /// machine: the group's main folder is its folder there, when it has one.
    public static func groups(_ ordered: [DaemonAPI.FolderSummary], here: MachineRef = .mac) -> [Group] {
        // Each slot is a folder alone, or the first folder of a project.
        var slots: [(project: String?, folders: [DaemonAPI.FolderSummary])] = []
        var slotOf: [String: Int] = [:]
        for summary in ordered {
            guard let project = summary.project else {
                slots.append((nil, [summary]))
                continue
            }
            if let at = slotOf[project] {
                slots[at].folders.append(summary)
            } else {
                slotOf[project] = slots.count
                slots.append((project, [summary]))
            }
        }
        return slots.map { slot in
            let main = slot.folders.first { $0.host == here } ?? slot.folders[0]
            return Group(main: main, others: slot.folders.filter { $0.key != main.key })
        }
    }

    /// The name the group's row shows. One folder: its own label, `server:Folder` on a
    /// server, as before. Several: the project's name, or the main folder's while the
    /// project's name is not known.
    public static func label(_ group: Group, projectName: String?,
                             hostLabel: (MachineRef) -> String) -> String {
        guard !group.others.isEmpty else { return SidebarOrder.label(group.main, hostLabel: hostLabel) }
        return projectName ?? group.main.name
    }

    /// Each folder's group name, which a smart group's row says after its title: its own
    /// label alone, or its project's name.
    public static func labels(_ groups: [Group], projectName: (String?) -> String?,
                              hostLabel: (MachineRef) -> String) -> [FolderKey: String] {
        var labels: [FolderKey: String] = [:]
        for group in groups {
            let name = label(group, projectName: projectName(group.main.project), hostLabel: hostLabel)
            for folder in group.folders { labels[folder.key] = name }
        }
        return labels
    }

    /// The folder whose connectors the group's Connectors row shows (#3407): the one on this
    /// machine, else the first whose machine answers, else the main one. The repository's
    /// `.agents/mcp.json` is the same in every clone, so any one folder is correct; health is
    /// read on each host, so one that answers says more.
    public static func connectorsFolder(_ group: Group, here: MachineRef = .mac,
                                        isOnline: (MachineRef) -> Bool) -> DaemonAPI.FolderSummary {
        group.folders.first { $0.host == here } ?? group.folders.first { isOnline($0.host) } ?? group.main
    }

    /// What a session's row in the group says after its title: its machine's name, when the
    /// group's folders are on more than one machine and the session is not on this one.
    public static func machineMark(of agent: Agent, in group: Group, here: MachineRef = .mac,
                                   hostLabel: (MachineRef) -> String) -> String? {
        guard group.spansMachines, agent.host != here else { return nil }
        return hostLabel(agent.host)
    }

    /// A folder's machine, as the group's Folders list says it.
    public enum MachineState: String, Sendable {
        case online, offline, stopped
    }

    /// Stopped when its workspace is (#691), offline when it does not answer, else online.
    public static func state(offline: Bool, workspaceState: String?) -> MachineState {
        if workspaceState == "stopped" { return .stopped }
        return offline ? .offline : .online
    }

    /// The group's menu item that lists the project's folders (#3278).
    public static let foldersMenu = "Folders"
    public static let openFolder = "Open Folder"
    public static let folderSettings = "Folder Settings…"

    /// One folder in the Folders list: "Agents — devbox, online".
    public static func folderLine(_ summary: DaemonAPI.FolderSummary, machine: String, state: MachineState) -> String {
        "\(summary.name) — \(machine), \(state.rawValue)"
    }

    /// The project ids that more than one folder shares: the names the sidebar needs.
    public static func sharedProjects(_ groups: [Group]) -> Set<String> {
        Set(groups.filter { !$0.others.isEmpty }.compactMap(\.main.project))
    }
}

/// The names of the projects the sidebar groups (#3278), read from the control plane, which
/// keeps them (#2317). Asked again whenever the set of projects with several folders
/// changes; a project not read yet goes by its main folder's name.
@MainActor
@Observable
public final class ProjectNames {
    public private(set) var names: [String: String] = [:]
    /// Every project as the last read that worked listed it (#9179): Project Settings and
    /// Move… read them here, not with a `projects/list` of their own.
    public private(set) var projects: [DaemonAPI.Project] = []
    /// Why the last read failed, while `failed` (#9179): Move… says it, with Try Again.
    @ObservationIgnored public private(set) var failure: (any Error)?
    /// Every project's id, from the last read that worked; nil until one has (#8730).
    public private(set) var ids: Set<String>?
    /// Whether the last read failed (#8732): the names it had stay.
    public private(set) var failed = false
    /// How many times it has read the list (#8886, #8960): what a window's open costs the
    /// control plane, for the window's signpost.
    @ObservationIgnored public private(set) var reads = 0

    /// How long a read that worked answers every load (#8886): N windows that open at once
    /// read the list once, not N times.
    public static let fresh: TimeInterval = 10
    /// How long a read that worked keeps a refused one from showing as failed (#8886): Open
    /// Project does not say "Could not read your projects" while it has a recent list.
    public static let trusted: TimeInterval = 120

    @ObservationIgnored private var inFlight: Task<Void, Never>?
    /// The one read after a fresh list, for a project it did not have (#8886).
    @ObservationIgnored private var later: Task<Void, Never>?
    @ObservationIgnored private var worked: Date?
    @ObservationIgnored private let now: () -> Date
    @ObservationIgnored private let sleep: (TimeInterval) async -> Void

    public init(now: @escaping () -> Date = Date.init,
                sleep: @escaping (TimeInterval) async -> Void = { try? await Task.sleep(for: .seconds($0)) }) {
        self.now = now
        self.sleep = sleep
    }

    public func name(of id: String?) -> String? { id.flatMap { names[$0] } }

    /// The project `id`, as the last read that worked listed it.
    public func project(_ id: String?) -> DaemonAPI.Project? {
        guard let id else { return nil }
        return projects.first { $0.id == id }
    }

    /// Reads every project's name. Nothing without a control plane, or with no project to
    /// name; a failed read keeps the names it had. `force` (Try Again) reads even when the
    /// last read is fresh.
    /// With `every`, it reads even with no id to name (#9179): a picker of every project.
    public func load(_ ids: Set<String>, from control: DaemonClient?, force: Bool = false, every: Bool = false) async {
        guard let control else { return }
        await load(ids, force: force, every: every) {
            try await control.call(DaemonAPI.Method.projectsList, DaemonAPI.Empty(),
                                   returning: DaemonAPI.ProjectList.self)
        }
    }

    /// The same with the read given (#8886): N windows that open together read the list once.
    /// A load joins a read in flight, and does not read again for `fresh` seconds after one that
    /// worked. A project that list did not have (made since, or removed) is read for once, when
    /// the list is no longer fresh.
    public func load(_ ids: Set<String>, force: Bool = false, every: Bool = false,
                     read: @escaping @MainActor () async throws -> DaemonAPI.ProjectList) async {
        guard every || !ids.isEmpty else { return }
        if let inFlight { return await inFlight.value }
        if !force, let worked {
            let age = now().timeIntervalSince(worked)
            if age < Self.fresh {
                if !ids.isSubset(of: self.ids ?? []), later == nil {
                    later = Task { @MainActor in
                        await self.sleep(Self.fresh - age)
                        self.later = nil
                        await self.load(ids, force: true, read: read)
                    }
                }
                return
            }
        }
        reads += 1
        let task = Task { @MainActor in
            defer { self.inFlight = nil }
            let list: DaemonAPI.ProjectList
            do {
                list = try await read()
            } catch {
                // A refused read (the control plane's limit) after a recent one that worked is
                // not a failure the window shows.
                if let worked = self.worked, self.now().timeIntervalSince(worked) < Self.trusted { return }
                self.failed = true
                self.failure = error
                return
            }
            self.worked = self.now()
            self.failed = false
            self.failure = nil
            if self.projects != list.projects { self.projects = list.projects }
            self.names = Dictionary(list.projects.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
            self.ids = Set(list.projects.map(\.id))
        }
        inFlight = task
        await task.value
    }
}

public extension DaemonAPI.FolderSummary {
    /// Whether `other` is this folder as it was, but for what each line or start of one of
    /// its sessions changes (#9062): its last activity, counts and cost. A view that frames
    /// a window with a summary takes a new one only when this is false; one that draws those
    /// values reads the folder's own observed summary.
    func sameShape(_ other: Self) -> Bool {
        var mine = self, theirs = other
        mine.lastActivityAt = .distantPast; theirs.lastActivityAt = .distantPast
        mine.counts = [:]; theirs.counts = [:]
        mine.costToDate = [:]; theirs.costToDate = [:]
        mine.unmeasuredAgents = 0; theirs.unmeasuredAgents = 0
        return mine == theirs
    }
}
