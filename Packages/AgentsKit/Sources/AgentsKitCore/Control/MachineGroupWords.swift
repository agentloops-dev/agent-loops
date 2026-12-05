import Foundation

/// What the Mac's machine group screens say (#7972, the gate 2 wireframes of #7594): the provider
/// card's rows, a group's page, its members' install states and the sheets' notes. The web page's
/// port (#6840) uses the same words.
public enum MachineGroupWords {
    public typealias Environment = DaemonAPI.MachineEnvironment

    /// Where sessions may start when no policy layer sets `sessionEnvironments` (data model §4).
    public static let defaultSessionEnvironments: [Environment] = [.development, .test]

    public static let sectionTitle = "Machine groups"
    public static let discover = "Discover Groups…"
    public static let changed = "This group changed. Look at it again."
    public static let choose = "Choose an environment"
    public static let registerNote = "Registration lists the members. The group owner can approve installation later."
    public static let emptyTitle = "No registered machine groups"
    public static let noMembers = "No members"
    public static let historyNote = "Read when opened"

    public static func title(_ environment: Environment) -> String {
        switch environment {
        case .development: "Development"
        case .test: "Test"
        case .staging: "Staging"
        case .production: "Production"
        }
    }

    public static func emptyLine(provider: String) -> String { "Discover autoscale pools from \(provider)." }

    /// "3 registered groups" on the provider card's Machine groups row.
    public static func registeredLine(_ count: Int) -> String {
        count == 1 ? "1 registered group" : "\(count) registered groups"
    }

    /// A group's row on the provider card: "Staging · 8 members · 4 installed", or with
    /// "Install approval required" in place of the installs when nobody approved them.
    public static func groupLine(_ group: DaemonAPI.MachineGroupFields, counts: DaemonAPI.MachineGroupCounts?) -> String {
        var parts = [title(group.environment)]
        if let counts {
            parts.append(counts.memberCount == 1 ? "1 member" : "\(counts.memberCount) members")
            parts.append(group.install == nil ? "Install approval required" : "\(counts.machineCount) installed")
        } else if group.install == nil {
            parts.append("Install approval required")
        }
        if let problem = group.listProblem, !problem.isEmpty { parts.append("Couldn’t list: \(problem)") }
        return parts.joined(separator: " · ")
    }

    /// Whether sessions may start on a machine in this environment.
    public static func allowsSessions(_ environment: Environment, allowed: [Environment] = defaultSessionEnvironments) -> Bool {
        allowed.contains(environment)
    }

    /// The environment row's line on a group's page.
    public static func sessionsLine(_ environment: Environment, allowed: [Environment] = defaultSessionEnvironments) -> String {
        allowsSessions(environment, allowed: allowed) ? "Sessions allowed"
            : "Sessions blocked by policy · agentsd reports its version"
    }

    /// The install row's line on a group's page.
    public static func installLine(_ install: DaemonAPI.MachineGroupInstallApproval?, approver: String? = nil) -> String {
        guard let install else { return "Approval required · Agent Loops lists members" }
        let who = approver.map { "Approved by \($0)" } ?? "Approved"
        return "\(who) · Install on new members is \(install.newMembers ? "on" : "off")"
    }

    /// The members row's line: "500 listed · 312 installed · 4 installing · 180 queued · 4 failed ·
    /// Desired 500 · Min 100 · Max 500", with the install states the control plane counted (#8128).
    public static func membersLine(_ group: DaemonAPI.MachineGroupFields, listed: Int,
                                   installs: DaemonAPI.MachineGroupInstallCounts? = nil) -> String {
        var parts = ["\(listed) listed"]
        if let installs {
            for state in [DaemonAPI.MachineGroupInstallState.installed, .installing, .queued, .failed] where installs[state] > 0 {
                parts.append("\(installs[state]) \(state.rawValue)")
            }
        }
        if let desired = group.desired { parts.append("Desired \(desired)") }
        if let min = group.min { parts.append("Min \(min)") }
        if let max = group.max { parts.append("Max \(max)") }
        return parts.joined(separator: " · ")
    }

    /// The member filter's choices (#8128): every member, or one install state.
    public static func filterTitle(_ state: DaemonAPI.MachineGroupInstallState?) -> String {
        switch state {
        case nil: "All members"
        case .installed: "Installed"
        case .installing: "Installing"
        case .queued: "Queued"
        case .failed: "Install failed"
        case .waiting: "Waiting"
        }
    }

    public static let searchPrompt = "Search members"
    public static let noMatches = "No members match"
    public static let clearFilter = "Show All Members"
    public static let showFailed = "Show Failed Members"

    /// Under a filtered member list: "4 of 500 members match".
    public static func matchedLine(_ matched: Int, of listed: Int) -> String {
        "\(matched) of \(listed) \(listed == 1 ? "member matches" : "members match")"
    }

    /// A member's install state, as its row says it.
    public enum MemberState: Equatable, Sendable {
        case installed, installing, queued, failed, awaitingApproval, notRunning, noAddress, possibleMatch, linked

        public var words: String {
            switch self {
            case .installed: "Installed"
            case .installing: "Installing"
            case .queued: "Queued"
            case .failed: "Install failed"
            case .awaitingApproval: "Awaiting approval"
            case .notRunning: "Waiting for member to run"
            case .noAddress: "Waiting for an address"
            case .possibleMatch: "Possible match"
            case .linked: "Linked"
            }
        }
    }

    /// What a member's row says. A member with a machine is installed (or linked, with no
    /// install of ours); one with no machine, by its install, or what it waits for.
    public static func state(of member: DaemonAPI.MachineGroupMember, approved: Bool, possibleMatch: Bool) -> MemberState {
        if member.machine != nil { return member.install == nil ? .linked : .installed }
        switch member.install?.state {
        case "installed": return .installed
        case "installing": return .installing
        case "failed": return .failed
        case "waiting": return member.state == "running" ? .queued : .notRunning
        default: break
        }
        if possibleMatch { return .possibleMatch }
        if !approved { return .awaitingApproval }
        if member.state != "running" { return .notRunning }
        if member.address == nil { return .noAddress }
        return .queued
    }

    /// A member's provider state: "Running" for `running`.
    public static func providerState(_ state: String) -> String {
        state.isEmpty ? "Unknown" : state.prefix(1).uppercased() + state.dropFirst()
    }

    /// The machines that may be this member (data model §5): with the member's name, in no group
    /// and linked to no provider. Never linked by itself; Link… asks.
    public static func possibleMatches(_ member: DaemonAPI.MachineGroupMember,
                                       among machines: [DaemonAPI.ControlMachine]) -> [DaemonAPI.ControlMachine] {
        possibleMatches(member, in: possibleMatchCandidates(among: machines))
    }

    /// The machines that can be a member's possible match, by name: a page of members looks each
    /// one up here, so it reads the machines once, not once for each member (#8120).
    public static func possibleMatchCandidates(among machines: [DaemonAPI.ControlMachine]) -> [String: [DaemonAPI.ControlMachine]] {
        Dictionary(grouping: machines.filter { $0.group == nil && $0.workspace == nil }, by: \.name)
    }

    public static func possibleMatches(_ member: DaemonAPI.MachineGroupMember,
                                       in candidates: [String: [DaemonAPI.ControlMachine]]) -> [DaemonAPI.ControlMachine] {
        guard member.machine == nil, member.install == nil else { return [] }
        return candidates[member.name] ?? []
    }

    /// The banner over a group's page when an install failed.
    public static func failedLine(_ member: DaemonAPI.MachineGroupMember) -> String {
        "Install failed on \(member.name) after 3 attempts."
    }

    /// The banner over a group's page with every failed member counted (#8128): one by its name
    /// when the page has it, else how many.
    public static func failedLine(count: Int, named member: DaemonAPI.MachineGroupMember?) -> String {
        if count <= 1, let member { return failedLine(member) }
        return count == 1 ? "Install failed on 1 member after 3 attempts." : "Install failed on \(count) members after 3 attempts."
    }

    // MARK: Sheets

    public static func approvalTitle() -> String { "Approve agentsd installation?" }

    public static func approvalHeader(_ group: DaemonAPI.MachineGroupFields, provider: String) -> String {
        "\(group.name) · \(provider) · \(title(group.environment))"
    }

    public static func approvalCount(_ members: Int) -> String {
        "\(members == 1 ? "1 member" : "\(members) members"). Installation starts on running members with an address."
    }

    /// What the approval covers, in the card's words (data model §3).
    public static func approvalNote(carrier: String, user: String, environment: Environment,
                                    allowed: [Environment] = defaultSessionEnvironments) -> String {
        let shown = user.isEmpty ? "the ssh user" : user
        let sessions = allowsSessions(environment, allowed: allowed)
            ? "\(title(environment)) policy allows sessions."
            : "\(title(environment)) policy blocks sessions. agentsd reports its version."
        return "\(carrier) connects over SSH and installs agentsd as \(shown), without sudo. "
            + "This approval covers each eligible member. \(sessions)"
    }

    public static func keyNote(carrier: String) -> String {
        "Add the SSH public key of \(carrier) to the pool template, so it can connect to each member."
    }

    /// The approval's key note when the carrying machine said no ssh public key (#8093): it
    /// has none in ~/.ssh, or it is older than the key in its hello.
    public static func keyMissingNote(carrier: String) -> String {
        "\(carrier) has no SSH public key to show. Make one on it with ssh-keygen -t ed25519 and update or restart agentsd there. Then add the key to the pool template."
    }

    public static let copyPublicKey = "Copy Public Key"

    /// Why an ssh user or port can't be saved; nil when they can.
    public static func sshProblem(user: String, port: String) -> String? {
        let user = user.trimmingCharacters(in: .whitespaces)
        if user.isEmpty { return "Type the SSH user." }
        if user.contains(where: { $0.isWhitespace || $0 == "@" }) { return "Type only the user name, with no spaces or @." }
        let port = port.trimmingCharacters(in: .whitespaces)
        if !port.isEmpty, Int(port).map({ (1...65535).contains($0) }) != true { return "Type a port from 1 to 65535." }
        return nil
    }

    public static func stopTitle(_ group: String) -> String { "Stop installs for \(group)?" }
    public static let stopNote = "Agent Loops stops starting installs for this group. The installed machines stay."

    /// The environment sheet's lines.
    public static func environmentNow(_ environment: Environment) -> String {
        "Current environment is \(title(environment)). All group machines inherit the new environment."
    }

    /// The session impact the control plane said (`data.running`).
    public static func runningStop(_ running: Int) -> String {
        running == 1 ? "1 running session will stop." : "\(running) running sessions will stop."
    }

    public static func allowedLine(_ allowed: [Environment] = defaultSessionEnvironments) -> String {
        let names = allowed.map(title)
        let list = names.count <= 1 ? (names.first ?? "no environment")
            : names.dropLast().joined(separator: ", ") + " and " + (names.last ?? "")
        return "The effective policy allows \(list)."
    }

    public static func conflictLine(asked: Environment, now: Environment) -> String {
        "Current environment is \(title(now)). Your requested environment was \(title(asked))."
    }

    public static func removeTitle(_ group: String) -> String { "Remove \(group)?" }

    public static func removeNote(machines: Int, environment: Environment) -> String {
        machines == 0 ? "Agent Loops stops listing this group."
            : "Agent Loops stops listing this group. The \(machines == 1 ? "linked machine keeps its" : "\(machines) linked machines keep their") \(title(environment)) environment."
    }

    public static func removeMachines(_ machines: Int) -> String {
        machines == 1 ? "Also remove the machine from Agent Loops" : "Also remove the \(machines) machines from Agent Loops"
    }

    public static func removeProvider(_ provider: String) -> String { "The pool and its members stay in \(provider)." }

    public static func linkTitle() -> String { "Link an existing machine?" }

    public static func linkNote(member: String, provider: String) -> String {
        "\(provider) lists \(member). Its name matches a machine already in Agent Loops."
    }

    public static func linkAfter(group: String, environment: Environment,
                                 allowed: [Environment] = defaultSessionEnvironments) -> String {
        allowsSessions(environment, allowed: allowed)
            ? "The machine will join \(group) and use \(title(environment)) policy."
            : "The machine will join \(group) and use \(title(environment)) policy. Running sessions that policy blocks will stop."
    }

    /// A scaling event's row: its state, and when.
    public static func historyTitle(_ event: DaemonAPI.MachineGroupHistoryEvent) -> String {
        event.description.flatMap { $0.isEmpty ? nil : $0 } ?? providerState(event.state)
    }

    /// A discovered pool in Register's picker: "ledger-workers (desired 12)", "(registered)".
    public static func poolChoice(_ pool: DaemonAPI.MachineGroupDiscovered) -> String {
        if pool.registered { return "\(pool.name) (registered)" }
        return pool.desired.map { "\(pool.name) (desired \($0))" } ?? pool.name
    }

    public static func discoveryMore(_ more: Int?) -> String? {
        guard let more, more > 0 else { return nil }
        return "And \(more) more pools. Agent Loops shows the first 50."
    }

    /// Why a name can't be saved; nil when it can (data model: at most 64 characters).
    public static func nameProblem(_ name: String) -> String? {
        name.count > 64 ? "Use 64 characters or fewer." : nil
    }
}
