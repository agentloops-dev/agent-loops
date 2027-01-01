import Foundation

/// The sessions agents started in a folder (028, #64), and the queue their starts wait in.
///
/// Nothing limits how many run (#8542) or how many are not archived (#10769). A start waits
/// in the **queue** (#362) only while a workflow or the machine's capacity holds starts: saved,
/// nothing spawned, and started by the daemon, oldest first, once the hold ends. The queue
/// has a size, so stored starts stay bounded; a start past it is refused.
///
/// The switches (agents may archive, continue when back, archive when merged, start on other
/// machines) are set per folder by the person only: `folders/setHelperLimits` is not in the
/// agent's allowlist. They are kept in the folder's own `.agents/folder.json` (#126), so they
/// travel with it.
public enum HelperLimit {
    /// How many may wait in a folder's queue (#362), by default and at most.
    public static let defaultQueued = 5
    public static let maximumQueued = 20
    /// Whether an agent may archive the agents it started (#120) in a folder with no
    /// setting. On: a lead that archives its finished helpers frees their places
    /// without waiting on the person, who can still bring any of them back.
    public static let defaultAgentsMayArchive = true
    /// Whether a session whose pull request merges is archived (#2886) in a folder with
    /// no setting. On: sessions whose work has landed do not pile up in the list.
    public static let defaultArchiveWhenMerged = true

    /// The places in use in a folder: every agent another agent started there that
    /// has not been archived, plus starts that have taken a place and not yet made
    /// their agent.
    ///
    /// Stopped, finished and asking-to-be-archived ones count. Only archiving gives this place back,
    /// so a folder cannot quietly fill with idle agents nobody sees.
    public static func placesInUse(in folder: URL, agents: some Sequence<Agent>,
                                   reserved: Int = 0) -> Int {
        helpers(in: folder, agents: agents).count + reserved
    }

    /// How many of a folder's helpers are running, plus starts that have taken a
    /// place and not yet made their agent. See `isRunning`.
    public static func running(in folder: URL, agents: some Sequence<Agent>,
                               reserved: Int = 0, comingBack: Set<UUID> = []) -> Int {
        runningHelpers(in: folder, agents: agents, comingBack: comingBack).count + reserved
    }

    /// Whether a helper holds a running place.
    ///
    /// Running is a turn, as agentsd's `helperRunning` counts it (#4377):
    /// - `starting`, `running` and `waitingOnUser` — working, or mid-turn on a
    ///   permission question or a form;
    /// - one the daemon is bringing back after a restart (`comingBack`).
    ///
    /// Not running: finished, stopped, waiting on events or a block (it uses no runtime,
    /// and runs again when it wakes, over the limit if need be), asking to be archived
    /// (#584), and archived. One that asks once its turn ends is still in that turn, so
    /// it counts until the turn ends.
    public static func isRunning(_ agent: Agent, comingBack: Set<UUID> = []) -> Bool {
        if agent.state == .archived { return false }
        if agent.archiveRequest?.isRequested == true { return false }
        return agent.state.hasTurnInFlight || comingBack.contains(agent.id)
    }

    /// The agents holding a folder's not-archived places, oldest first — what a
    /// refusal names. Queued ones hold none yet.
    public static func helpers(in folder: URL, agents: some Sequence<Agent>) -> [Agent] {
        let folder = Folder.standardize(folder)
        return agents
            .filter { $0.startedByAgent != nil && $0.state != .archived && $0.state != .queued
                      && $0.folderPath == folder }
            .sorted { $0.createdAt < $1.createdAt }
    }

    /// A folder's queue (#362), first in first: the order they will start in.
    public static func queue(in folder: URL, agents: some Sequence<Agent>) -> [Agent] {
        let folder = Folder.standardize(folder)
        return agents
            .filter { $0.state == .queued && $0.folderPath == folder }
            .sorted { ($0.createdAt, $0.id.uuidString) < ($1.createdAt, $1.id.uuidString) }
    }

    /// Where a queued agent stands in its folder's queue, counting from 1; nil when it
    /// is not queued. What a row says ("Queued, 2nd") and what `list_sessions` with `started_by: me` says.
    public static func queuePosition(of agent: Agent, among agents: some Sequence<Agent>) -> Int? {
        guard agent.state == .queued else { return nil }
        return queue(in: agent.folderPath, agents: agents).firstIndex { $0.id == agent.id }.map { $0 + 1 }
    }

    /// What a row calls a queued agent, in all three clients: "Queued", or with its
    /// place when it has one ("Queued, 1st").
    public static func queuedLabel(position: Int?) -> String {
        guard let position else { return "Queued" }
        return "Queued, \(ordinal(position))"
    }

    /// Start now (#5156): the person starts a queued session at once, past the running
    /// limit. Called Send now, as a queued prompt's is (Alex, PR #5172): in the row menus,
    /// and under the session's queued words in its chat.
    public static let startNowLabel = "Send Now"
    public static let startNowHelp = "Start this session now, ahead of the queue"

    /// Whether Start now is offered: a session an agent started that waits in the queue.
    public static func canStartNow(_ agent: Agent) -> Bool {
        agent.state == .queued && agent.startedByAgent != nil
    }

    public static func ordinal(_ n: Int) -> String {
        let tens = n % 100
        let suffix = (11...13).contains(tens) ? "th"
            : [1: "st", 2: "nd", 3: "rd"][n % 10] ?? "th"
        return "\(n)\(suffix)"
    }

    /// The agents holding a folder's running places, oldest first.
    public static func runningHelpers(in folder: URL, agents: some Sequence<Agent>,
                                      comingBack: Set<UUID> = []) -> [Agent] {
        helpers(in: folder, agents: agents).filter { isRunning($0, comingBack: comingBack) }
    }
}

/// One folder's helper limits, as the person set them (#64, #362), and whether agents
/// may archive the helpers they started (#120). Kept in `.agents/folder.json` (#126).
///
/// Each is nil until the person sets it, which is the default. `running` and `notArchived`
/// are read from older files and never enforced (#8542, #10769).
public struct HelperLimits: Codable, Hashable, Sendable {
    public var running: Int?
    public var notArchived: Int?
    /// How many may wait in the queue (#362). Nil is `HelperLimit.defaultQueued`.
    public var queued: Int?
    /// Whether `archive_session` archives a session the caller started at once in this
    /// folder, rather than asking the person (#120, #638). Nil is the default,
    /// `HelperLimit.defaultAgentsMayArchive`.
    public var agentsMayArchive: Bool?
    /// Whether a helper's turn refused for a spent allowance waits for it at once, as if
    /// the person had chosen Continue (#1918). Nil is off.
    public var continueWhenBack: Bool?
    /// Whether a session whose pull request merges is archived, once its turn has ended and
    /// its worktree has nothing uncommitted (#2886). Nil is the default,
    /// `HelperLimit.defaultArchiveWhenMerged`.
    public var archiveWhenMerged: Bool?
    /// Whether `start_session` with a machine starts the session on another of the person's
    /// machines without asking first (#2928). Nil is off.
    public var agentsMayStartOnMachines: Bool?

    public init(running: Int? = nil, notArchived: Int? = nil, queued: Int? = nil,
                agentsMayArchive: Bool? = nil, continueWhenBack: Bool? = nil,
                archiveWhenMerged: Bool? = nil, agentsMayStartOnMachines: Bool? = nil) {
        self.running = running
        self.notArchived = notArchived
        self.queued = queued
        self.agentsMayArchive = agentsMayArchive
        self.continueWhenBack = continueWhenBack
        self.archiveWhenMerged = archiveWhenMerged
        self.agentsMayStartOnMachines = agentsMayStartOnMachines
    }

    /// Whether agents may archive the helpers they started here: the person's
    /// choice, or the default.
    public var mayArchive: Bool { agentsMayArchive ?? HelperLimit.defaultAgentsMayArchive }

    /// Whether a session is archived when its pull request merges: the person's choice, or
    /// the default.
    public var archivesWhenMerged: Bool { archiveWhenMerged ?? HelperLimit.defaultArchiveWhenMerged }

    /// How many may wait in the queue: the person's number, or the default, between 1
    /// and its maximum whatever the file says.
    public var effectiveQueued: Int {
        Self.clamp(queued ?? HelperLimit.defaultQueued, to: HelperLimit.maximumQueued)
    }

    private static func clamp(_ value: Int, to maximum: Int) -> Int {
        Swift.max(1, Swift.min(value, maximum))
    }

    /// Nil when all are the defaults, so a folder that never changed them keeps no
    /// record of it. A switch set to its default is kept as no choice at all.
    public var orNilIfDefault: HelperLimits? {
        var kept = self
        if kept.agentsMayArchive == HelperLimit.defaultAgentsMayArchive { kept.agentsMayArchive = nil }
        if kept.continueWhenBack == false { kept.continueWhenBack = nil }
        if kept.archiveWhenMerged == HelperLimit.defaultArchiveWhenMerged { kept.archiveWhenMerged = nil }
        if kept.agentsMayStartOnMachines == false { kept.agentsMayStartOnMachines = nil }
        return kept.running == nil && kept.notArchived == nil && kept.queued == nil
            && kept.agentsMayArchive == nil && kept.continueWhenBack == nil
            && kept.archiveWhenMerged == nil && kept.agentsMayStartOnMachines == nil ? nil : kept
    }
}
