import Foundation

/// What the control plane answers itself, and says (058, contracts/control-api.md).
public extension DaemonAPI.Method {
    static let controlStatus = "control/status"
    static let hostsList = "machines/list"
    /// `{machines, set?, add?, remove?}`: a person's labels on one machine or many (#5284).
    static let hostsSetLabels = "machines/setLabels"
    static let hostsStartEnroll = "machines/startEnroll"
    static let hostsInstall = "machines/install"
    static let hostsCheckAgain = "machines/checkAgain"
    static let hostsUpdate = "machines/update"
    static let hostsRemove = "machines/remove"
    /// Try Again on a machine's set-up (#5357).
    static let hostsRetrySetup = "machines/retrySetup"
    /// `MachineCancelSetup` → `MachineSetupRetryResult` (#9952): stop a guided EC2 set-up; the
    /// instance stays in the state it is in.
    static let hostsCancelSetup = "machines/cancelSetup"
    /// `Empty` → `SetupRootCommand`, on the machine whose scripts they are (#7159): the line that
    /// runs its approved root.sh as root on another machine, by hand.
    static let setupRootCommand = "setup/rootCommand"
    /// `Empty` → `SetupRootLog`, on the machine root.sh ran on (#7159): its root.log, for Show Log.
    static let setupRootLog = "setup/rootLog"
    /// `SetupRootAgain` → `Empty`, on the machine root.sh ran on (#7159): read its result again.
    static let setupRootAgain = "setup/rootAgain"
    /// `machines/sshHosts` (#610): the hosts in the control plane's ssh config, as `ssh -G`
    /// resolves each, with no network. `{destination}` resolves just that, as typed.
    /// `[SSHHost]`.
    static let hostsSSHHosts = "machines/sshHosts"
    /// `Empty` → `Empty`, an admin's only (#997): a new control key; members take it as
    /// they connect again, with no new pairing.
    static let controlRotate = "control/rotate"
    /// `Empty` → `Empty`, an admin's only (#4252): the control plane stops, and Agents Host's
    /// launch agent starts it again (`ControlStatus.restartable`).
    static let controlRestart = "control/restart"
    /// `Empty` → `WebRemoteStatus`, an admin's only (#4252): open the loopback listener
    /// again when it isn't serving (Try Again).
    static let controlRetryWeb = "control/retryWeb"
    /// `WebServe` → `WebRemoteStatus`, an admin's only (#4252, 071 FR-002): serve Agents to
    /// browsers on this Mac, or stop; the control plane keeps it.
    static let controlSetWeb = "control/setWeb"
    /// `ConnectAnother.Request` → `Empty` (#4257): a client asks the window on the control
    /// plane's Mac to connect it to another; an admin's only.
    static let controlConnectAnother = "control/connectAnother"
    /// `ConnectAnother.Report` → `Empty`: the window says where it is in that connect.
    static let controlConnectReport = "control/connectReport"
    /// `PlaneMove.Ask` → `Empty` (#4255): a client asks the window on the Mac that moves the
    /// control plane to do one step of Move to Another Machine… or Run It Here Again…; an
    /// admin's only.
    static let controlPlaneMove = "control/planeMove"
    /// `PlaneMove.Report` → `Empty`: the window says how that move stands.
    static let controlPlaneMoveReport = "control/planeMoveReport"
    static let clientsList = "clients/list"
    static let clientsStartPairing = "clients/startPairing"
    static let clientsStopPairing = "clients/stopPairing"
    static let clientsAnnounce = "clients/announce"
    static let clientsForget = "clients/forget"
    /// A client forgets itself, and only itself (071 FR-015).
    static let clientsForgetSelf = "clients/forgetSelf"
    /// How each client reaches the control plane now (frame N, T080).
    static let clientsConnections = "clients/connections"
    /// `PushToken` (#1460): a device's own APNs token, for the control plane to push to
    /// when no Mac host relays its notices. Only the device sets its own.
    static let clientsSetPushToken = "clients/setPushToken"
    /// A browser's Web Push subscription (#1486), set by the page over its own session, and the
    /// control plane's VAPID key it subscribes with. Only the web page calls them.
    static let clientsSetWebPush = "clients/setWebPush"
    static let clientsWebPushKey = "clients/webPushKey"
    /// `ActivityToken` (#1744): the push token of one session's Live Activity on a device,
    /// for the control plane to update it by APNs. Only the device sets its own.
    static let clientsSetActivityToken = "clients/setActivityToken"

    // A host, on its channel 0.
    static let hostHello = "machine/hello"
}

public extension DaemonAPI.Notification {
    static let controlHostChanged = "control/hostChanged"
    static let controlClientChanged = "control/clientChanged"
    /// `MachineJoinStatus`: this Mac's host's join changed, as it said it (#113).
    static let controlThisMacHostChanged = "control/thisMacHostChanged"
    static let controlInstallProgress = "control/installProgress"
    /// `MachineTunnelChanged`: a server's reverse tunnel over ssh came up or went down (#435).
    static let controlTunnelChanged = "control/tunnelChanged"
    /// To a device on the old way, after the move (058, T085): `ControlMoved`.
    static let controlMoved = "control/moved"
    /// `ConnectAnother.Request`: a client asked for Connect to Another… (#4257); only the
    /// window whose Mac runs the control plane does it.
    static let controlConnectWanted = "control/connectWanted"
    /// `ConnectAnother.Report`: where the window is in that connect, to the person's clients.
    static let controlConnectReported = "control/connectReported"
    /// `PlaneMove.Ask`: a client asked for a step of a move of the control plane (#4255);
    /// only the window whose Mac it concerns does it.
    static let controlPlaneMoveWanted = "control/planeMoveWanted"
    /// `PlaneMove.Report`: how that move stands, to the person's clients.
    static let controlPlaneMoveReported = "control/planeMoveReported"
}

public extension DaemonAPI {
    /// `clients/setPushToken` (#1460): a device's APNs token, in hex, and which APNs it is
    /// from. No token takes it away.
    struct PushToken: Codable, Sendable, Hashable {
        public enum Environment: String, Codable, Sendable {
            case development, production

            /// A Debug build is signed for the sandbox; TestFlight and the App Store for production.
            public static var ofThisBuild: Environment {
                #if DEBUG
                .development
                #else
                .production
                #endif
            }
        }

        public var token: String?
        public var environment: Environment

        public init(token: Data?, environment: Environment) {
            self.token = token.map { $0.map { String(format: "%02x", $0) }.joined() }
            self.environment = environment
        }
    }

    /// `clients/setActivityToken` (#1744): the push token of one session's Live Activity,
    /// in hex, which APNs it is from, and when the turn began. No token takes it away.
    struct ActivityToken: Codable, Sendable, Hashable {
        public var agentID: UUID
        public var token: String?
        public var environment: PushToken.Environment
        public var startedAt: Date

        public var project: String?

        public init(agentID: UUID, token: Data?, environment: PushToken.Environment, startedAt: Date,
                    project: String? = nil) {
            self.project = project
            self.agentID = agentID
            self.token = token.map { $0.map { String(format: "%02x", $0) }.joined() }
            self.environment = environment
            self.startedAt = startedAt
        }
    }

    /// `control/status`.
    struct ControlStatus: Codable, Sendable, Hashable {
        public var name: String
        public var version: String
        public var homeHost: MachineRef?
        public var machineID: String
        /// When this run of the control plane started (frame D).
        public var startedAt: Date?
        /// The port clients and hosts reach it on over the network, if it listens on one.
        public var port: Int?
        /// The asking client's own record, so a window can mark itself "you".
        public var you: UUID?
        /// The web remote's loopback listener (071 R3): whether the page is served, and why
        /// not. Nil when this copy was not asked to serve it.
        public var web: WebRemoteStatus?
        /// Whatever runs it starts it again after `control/restart` (#4252): Agents Host's
        /// launch agent. Nil where nothing would.
        public var restartable: Bool?
        /// Where a browser anywhere opens the page, on the control plane's own domain
        /// (#1459): its https address. Nil when it serves no page there.
        public var publicWeb: String?
        /// The origin of the sandbox proxy that draws MCP Apps views on that page (#1484): a
        /// second name in front of the same control plane. Nil when it draws none there.
        public var publicViews: String?
        /// This Mac's host, as it says its join stands (#113), when the control plane runs
        /// beside it: "Couldn't join the control plane: …". Nil elsewhere.
        public var thisMacHost: MachineJoinStatus?
        /// Servers installed over an ssh tunnel that have not joined yet (#660), each with how
        /// its tunnel stands: they have no host row, so this is where ssh's reason shows.
        /// Nil from a control plane older than that, or one that holds no tunnels.
        public var unjoinedTunnels: [MachineTunnelChanged]?
        /// The control plane's own capabilities, and what it requires of hosts and clients
        /// (#1748). Nil from a control plane older than that.
        public var capabilities: [String]?
        /// The levels of its capabilities that are not GA, capability to level (#6579). Nil from a
        /// control plane older than that, and the client reads its own list.
        public var maturity: [String: String]?
        public var required: RequiredCapabilities?
        /// Who this client belongs to (#994). Nil from a control plane older than people.
        public var person: ControlPerson?

        public init(name: String, version: String, homeHost: MachineRef?, machineID: String,
                    startedAt: Date? = nil, port: Int? = nil) {
            self.name = name
            self.version = version
            self.homeHost = homeHost
            self.machineID = machineID
            self.startedAt = startedAt
            self.port = port
        }
    }

    /// Whether the control plane serves the web remote on its loopback port (071 R3): what
    /// Agents Host's row and the window's Settings say, rather than the address regardless.
    struct WebRemoteStatus: Codable, Sendable, Hashable {
        /// The port asked for: 8792 for Agents Host's copy.
        public var port: Int
        public var served: Bool
        /// Why not, when it isn't: `off`, `portInUse`, `build` or `failed`.
        public var reason: String?
        /// The error as the control plane met it.
        public var detail: String?

        /// The person turned it off (071 FR-002, #4252).
        public static let off = "off"
        public static let portInUse = "portInUse"
        public static let build = "build"

        public init(port: Int, served: Bool, reason: String? = nil, detail: String? = nil) {
            self.port = port
            self.served = served
            self.reason = reason
            self.detail = detail
        }

        public var address: String { "http://localhost:\(port)" }

        /// The person turned it off.
        public var isOff: Bool { !served && reason == Self.off }

        /// In plain words, for the row that would otherwise give the address.
        public var summary: String {
            if served { return "At \(address), for a browser on this Mac only." }
            switch reason {
            case Self.off: return "Off. Turn it on to use Agents at \(address), in a browser on this Mac only."
            case Self.portInUse: return "Not serving: port \(port) is in use by another app."
            case Self.build: return "Not serving: this copy of the Agents web app is damaged or missing."
            default: return "Not serving: port \(port) couldn’t be opened\(detail.map { " (\($0))" } ?? "")."
            }
        }
    }

    /// `control/setWeb`'s params (#4252).
    struct WebServe: Codable, Sendable, Hashable {
        public var on: Bool
        public init(on: Bool) { self.on = on }
    }

    /// What the control plane needs of a host and of a client to route for it (#1748).
    struct RequiredCapabilities: Codable, Sendable, Hashable {
        public var host: [String]
        public var client: [String]
    }

    /// One step of a machine's set-up (#5357), as `MachineSetupStep` on the wire.
    /// `setup/rootCommand` (#7159): the line to run as root, and the hash of the root.sh it runs.
    struct SetupRootCommand: Codable, Sendable, Hashable {
        public var command: String
        public var hash: String
        public init(command: String, hash: String) { self.command = command; self.hash = hash }
    }

    /// `setup/rootLog` (#7159): the end of root.log, and whether it is longer.
    struct SetupRootLog: Codable, Sendable, Hashable {
        public var text: String
        public var cut: Bool
        public init(text: String, cut: Bool) { self.text = text; self.cut = cut }
    }

    /// `setup/rootAgain` (#7159): with `rest`, the steps after Root set-up run too.
    struct SetupRootAgain: Codable, Sendable, Hashable {
        public var rest: Bool
        public init(rest: Bool) { self.rest = rest }
    }

    struct MachineSetupStep: Codable, Sendable, Hashable, Identifiable {
        public enum State: String, Codable, Sendable {
            case waiting, running, done, failed
            case needsYou = "needs-you"
        }

        /// `create`, `join`, `install`, `compare`, `root`, `runtimes`, `user`, `projects`, `signIn` or `smoke`.
        public var id: String
        public var state: State
        public var startedAt: Date?
        public var endedAt: Date?
        public var nextAttemptAt: Date?
        public var retryQueued: Bool?
        /// One line of what it is doing or did; for a failed Root set-up, root.log's last lines (#7154).
        public var detail: String?
        /// Why it failed, in the words of the provider or the machine.
        public var error: String?
        public var fromPool: Bool?
        public var slower: Bool?
        /// A running step that said nothing for 30 minutes is stuck (#9034): the time of its last
        /// report. It is not an end: its next report moves it on, and Retry runs it again.
        public var stuckSince: Date?
        /// The script that root set-up or your set-up ran (#7167, #7155): its SHA-256 in hexadecimal.
        public var hash: String?
        /// Done with a warning in its detail, such as a provider that can't run root set-up (#7154).
        public var warning: Bool?

        public init(id: String, state: State, startedAt: Date? = nil, endedAt: Date? = nil, detail: String? = nil,
                    error: String? = nil, fromPool: Bool? = nil, slower: Bool? = nil, hash: String? = nil,
                    warning: Bool? = nil, nextAttemptAt: Date? = nil, retryQueued: Bool? = nil,
                    stuckSince: Date? = nil) {
            self.id = id
            self.state = state
            self.startedAt = startedAt
            self.endedAt = endedAt
            self.nextAttemptAt = nextAttemptAt
            self.retryQueued = retryQueued
            self.detail = detail
            self.error = error
            self.fromPool = fromPool
            self.slower = slower
            self.stuckSince = stuckSince
            self.hash = hash
            self.warning = warning
        }
    }

    /// How a machine's set-up stands (#5357): `MachineSetup` on the wire.
    struct MachineSetup: Codable, Sendable, Hashable {
        public var steps: [MachineSetupStep]
        public var startedAt: Date
        public var readyAt: Date?
        /// A guided EC2 set-up (#9952): its operation, instance, Start and the key to verify.
        public var aws: MachineAWSSetup?

        public init(steps: [MachineSetupStep], startedAt: Date, readyAt: Date? = nil, aws: MachineAWSSetup? = nil) {
            self.aws = aws
            self.steps = steps
            self.startedAt = startedAt
            self.readyAt = readyAt
        }
    }

    /// A warm pool's hold on a machine it made and has not given to anyone yet (#10625):
    /// `MachineWarmPool` on the wire.
    struct MachineWarmPool: Codable, Sendable, Hashable {
        /// The pool's id.
        public var pool: String
        /// The pool's name.
        public var name: String
        /// `making`, `setting-up`, `ready` or `failed`.
        public var state: String

        public init(pool: String, name: String, state: String) {
            self.pool = pool
            self.name = name
            self.state = state
        }
    }

    /// One row of `machines/list`.
    struct ControlMachine: Codable, Sendable, Hashable, Identifiable {
        public var id: MachineRef
        public var name: String
        public var platform: String
        /// Its operating system (#8195): `darwin`, `linux` or `windows`; nil when not known, and
        /// from an older control plane.
        public var os: String?
        /// Its CPU architecture (#8195): `arm64` or `amd64`; nil when not known.
        public var arch: String?
        /// The machine provider that made it (#8195), lower case; nil when none did.
        public var provider: String?
        public var version: String
        /// `online`, `offline`, `connecting`, `needsUpdate` or `failed`; for a host linked to
        /// a workspace (#691) also `stopped`, `starting` or `stopping`.
        public var state: String
        public var reach: String
        public var machineID: String?
        public var group: String?
        public var environment: MachineEnvironment?
        /// A server behind a bastion dials the control plane through a reverse tunnel the
        /// control plane holds over ssh (#435): how that session stands. Nil for a host
        /// that dials it directly.
        public var tunnel: MachineTunnel?
        /// The provider's workspace it runs on, which can be started and stopped (#691).
        public var workspace: MachineWorkspace?
        /// `swift` or `go`, as the host said in `machine/hello` (#1134); nil when it never said.
        public var implementation: String?
        /// The capabilities the host said in its last `machine/hello` (#1748); nil from a host
        /// older than that, which is taken to have them all.
        public var capabilities: [String]?
        /// The levels of its capabilities that are not GA, as it said them in its last
        /// `machine/hello` (#6579); nil from a host older than that, and the client reads its own list.
        public var maturity: [String: String]?
        /// Of the control plane's required capabilities, the ones it does not have: it is
        /// then `needsUpdate`.
        public var missing: [String]?
        /// The control plane's version, when this host's is older (#8172); nil when it is as
        /// new, and from an older control plane.
        public var updateTo: String?
        /// How its set-up stands: the eight steps (#5357); nil for a machine that was never set up by Agents.
        public var setup: MachineSetup?
        /// The warm pool that holds it until a claim (#10625); nil for a machine no pool holds. Its
        /// row says the pool, not the claim's set-up steps (#7110), and pickers leave it out.
        public var warmPool: MachineWarmPool?
        /// Whether a picker (Run on, Move to, New session) may offer it: a pool's machine is
        /// given only by a claim.
        public var pickable: Bool { warmPool == nil }
        /// Its labels (#5284): key or key=value, the provider's (`os=`, `arch=`, `provider=`) and a person's.
        public var labels: [String]?
        /// The labels its provider sets itself; a person cannot change them.
        public var autoLabels: [String]?
        /// What it does (#6609): `agents`, `control` or both; nil from an older control plane, which means agents.
        public var roles: [String]?
        public var needsProject: Bool {
            guard let roles, !roles.isEmpty else { return true }
            return roles.contains("agents")
        }
        /// The control plane's count of host notes when it read this row (#9035), and the run
        /// that counted it: `HostRowNotes` keeps the newest. Nil from an older control plane.
        public var seq: Int?
        public var seqFrom: String?
        /// When it was last seen (#10462): now while online, else when it went away; nil for one never
        /// heard of, and from an older control plane. Machines are listed by it, newest first.
        public var lastSeen: Date?

        /// The labels a person set: all of them but the provider's.
        public var ownLabels: [String] {
            let auto = Set((autoLabels ?? []).map { $0.lowercased() })
            return (labels ?? []).filter { !auto.contains($0.lowercased()) }
        }

        /// Whether Update… (`machines/update`) is offered: it lacks a required capability
        /// (`needsUpdate`), or it runs an older build than the control plane's (#8172).
        public var offersUpdate: Bool { state == "needsUpdate" || updateTo != nil }

        /// Whether the host answers calls: `online`, or `needsUpdate`, which is connected and
        /// serves what its list says (#1771). Its features are gated by `has(_:)`.
        public var answers: Bool { Self.answers(state) }

        /// Whether a host in `state` answers calls (`answers`), for a state read from a notification.
        public static func answers(_ state: String?) -> Bool { state == "online" || state == "needsUpdate" }

        /// Whether the host can do what `capability` names (`Capability.chatBranch1`). True for
        /// a host that said no list: it works as it did before capabilities (#1748).
        public func has(_ capability: String) -> Bool {
            capabilities?.contains(capability) ?? true
        }
        /// The user who owns the machine (#994).
        public var owner: String?

        public init(id: MachineRef, name: String, platform: String, version: String, state: String,
                    reach: String, machineID: String?) {
            self.id = id
            self.name = name
            self.platform = platform
            self.version = version
            self.state = state
            self.reach = reach
            self.machineID = machineID
        }
    }

    /// The environment of a machine or machine group.
    enum MachineEnvironment: String, Codable, Sendable, CaseIterable {
        case development, test, staging, production
    }

    /// `machines/list` with a query (#5283): what the Machines page asks for (`MachineListQuery`).
    /// Every field is optional; a control plane with `machines/2` then answers `MachineList`.
    struct MachineListQuery: Codable, Sendable, Hashable {
        public enum Sort: String, Codable, Sendable, CaseIterable {
            case name, state, lastSeen, version, os, arch, provider
        }

        public var query: String?
        public var state: String?
        public var labels: [String]?
        public var provider: String?
        public var os: String?
        /// `arm64`, `amd64` or `unknown` (#8195).
        public var arch: String?
        public var version: String?
        public var sort: Sort?
        public var limit: Int?
        public var cursor: String?
        public var group: String?
        public var environment: MachineEnvironment?
        /// Only the machines with a folder in this project (#9461): a project's window.
        public var project: String?

        public init(query: String? = nil, state: String? = nil, labels: [String]? = nil, provider: String? = nil,
                    os: String? = nil, arch: String? = nil, version: String? = nil, sort: Sort? = nil, limit: Int? = nil,
                    cursor: String? = nil,
                    group: String? = nil, environment: MachineEnvironment? = nil, project: String? = nil) {
            self.query = query
            self.state = state
            self.labels = labels
            self.provider = provider
            self.os = os
            self.arch = arch
            self.version = version
            self.sort = sort
            self.limit = limit
            self.cursor = cursor
            self.group = group
            self.environment = environment
            self.project = project
        }
    }

    /// For each filter, how many machines have each of its values (`MachineCounts`).
    struct MachineCounts: Codable, Sendable, Hashable {
        public var state: [String: Int]?
        public var labels: [String: Int]?
        public var provider: [String: Int]?
        public var os: [String: Int]?
        /// Absent from a control plane older than #8195.
        public var arch: [String: Int]?
        public var version: [String: Int]?

        public init(state: [String: Int]? = nil, labels: [String: Int]? = nil, provider: [String: Int]? = nil,
                    os: [String: Int]? = nil, arch: [String: Int]? = nil, version: [String: Int]? = nil) {
            self.state = state
            self.labels = labels
            self.provider = provider
            self.os = os
            self.arch = arch
            self.version = version
        }
    }

    /// A page of `machines/list` (#5283): the machines, the next page's cursor (none on the
    /// last), how many match in all, and the counts (`MachineList`).
    struct MachineList: Codable, Sendable, Hashable {
        public var machines: [ControlMachine]
        public var next: String?
        public var total: Int
        public var counts: MachineCounts

        public init(machines: [ControlMachine], next: String? = nil, total: Int, counts: MachineCounts) {
            self.machines = machines
            self.next = next
            self.total = total
            self.counts = counts
        }
    }

    /// One host in the ssh config, and what `machines/detect` did with it (#429).
    struct DetectedServer: Codable, Sendable, Hashable, Identifiable {
        public enum Outcome: String, Codable, Sendable {
            /// It answered, and was installed: it joins by itself.
            case added
            /// A host by that name is already on the control plane.
            case known
            /// Another host's `ProxyJump` or `ProxyCommand` goes through it.
            case bastion
            /// It did not answer, or would not let ssh in without a prompt.
            case unreachable
            /// It answered, and the install failed.
            case failed
        }

        /// The `Host` name in the config.
        public var alias: String
        /// `user@hostname:port`, as `ssh -G` resolved it.
        public var resolved: String
        public var outcome: Outcome
        /// Why, in words, when it was not added.
        public var detail: String?

        public var id: String { alias }

        public init(alias: String, resolved: String, outcome: Outcome, detail: String? = nil) {
            self.alias = alias
            self.resolved = resolved
            self.outcome = outcome
            self.detail = detail
        }
    }

    /// A server ssh knows by a name, for Add a Machine's server box (#610).
    struct SSHHost: Codable, Sendable, Hashable, Identifiable {
        /// The `Host` name in the config, or the destination as typed.
        public var alias: String
        /// `user@hostname:port`, as `ssh -G` resolved it.
        public var resolved: String
        /// Reached through a `ProxyJump` or `ProxyCommand`: it rarely can dial back, so a
        /// tunnel is the default.
        public var throughBastion: Bool
        /// Another host's way in, not a server to add.
        public var isBastion: Bool
        /// A host by that name is on the control plane already.
        public var known: Bool

        public var id: String { alias }

        public init(alias: String, resolved: String, throughBastion: Bool, isBastion: Bool = false, known: Bool = false) {
            self.alias = alias
            self.resolved = resolved
            self.throughBastion = throughBastion
            self.isBastion = isBastion
            self.known = known
        }
    }

    /// A reverse tunnel over ssh to the control plane, held for one server (#435).
    struct MachineTunnel: Codable, Sendable, Hashable {
        /// Whether ssh has the server's end of the tunnel open now.
        public var up: Bool
        /// Why it is down, in ssh's words, when it said any.
        public var problem: String?
    }

    /// `control/tunnelChanged`: by name, since a server's tunnel is up before it joins.
    struct MachineTunnelChanged: Codable, Sendable, Hashable {
        public var name: String
        public var host: MachineRef?
        public var tunnel: MachineTunnel
    }

    /// `machine/hello`, on every connect of an uplink.
    struct MachineHello: Codable, Sendable, Hashable {
        /// Which host this is. Said only on the control plane's local socket, where the
        /// uid and the code signature are the door; over TLS the key says it, and this
        /// is ignored.
        public var host: MachineRef?
        public var version: String
        public var platform: String
        public var machineID: String
        public var name: String?
        /// The language the host is written in, `swift` or `go` (#1134), shown beside its
        /// version in Hosts. Nil from a host built before it was said.
        public var implementation: String?

        public init(host: MachineRef? = nil, version: String, platform: String, machineID: String, name: String? = nil,
                    implementation: String? = nil) {
            self.implementation = implementation
            self.host = host
            self.version = version
            self.platform = platform
            self.machineID = machineID
            self.name = name
        }
    }

    /// `attention/need`, unsealed, on a host's channel 0 (058, R6).
    ///
    /// A host no longer knows devices, so it cannot seal. It sends the need and whether
    /// it should buzz; `{withdraw}` is the need being over. The control plane chooses
    /// the device and seals.
    ///
    /// `waiting` is the host's whole Needs you count, the badge's (#1163): carried by every
    /// offer and withdrawal, and said on its own (`{waiting}`) when it moves with no need
    /// to offer, so a phone hears a count that changed at the Mac. Nil from an older host.
    struct AttentionNeed: Codable, Sendable, Hashable {
        public var need: Need?
        public var headline: Headline?
        public var buzz: Bool?
        public var withdraw: NeedID?
        public var waiting: Int?

        public init(need: Need?, headline: Headline?, buzz: Bool?, withdraw: NeedID?, waiting: Int? = nil) {
            self.need = need
            self.headline = headline
            self.buzz = buzz
            self.withdraw = withdraw
            self.waiting = waiting
        }

        public static func offer(_ need: Need, buzz: Bool, waiting: Int? = nil) -> AttentionNeed {
            AttentionNeed(need: need, headline: need.headline, buzz: buzz, withdraw: nil, waiting: waiting)
        }

        public static func withdraw(_ id: NeedID, waiting: Int? = nil) -> AttentionNeed {
            AttentionNeed(need: nil, headline: nil, buzz: nil, withdraw: id, waiting: waiting)
        }

        /// The count alone: nothing to offer or withdraw (#1163).
        public static func count(_ waiting: Int) -> AttentionNeed {
            AttentionNeed(need: nil, headline: nil, buzz: nil, withdraw: nil, waiting: waiting)
        }
    }


    /// `clients/forget`, `machines/remove`.
    struct ClientRequest: Codable, Sendable, Hashable {
        public var client: UUID
        public init(client: UUID) { self.client = client }
    }

    /// machines/setLabels (#5284). `set` replaces a machine's labels; `add` and `remove` change them.
    struct MachineLabelsRequest: Codable, Sendable, Hashable {
        public var machines: [MachineRef]
        public var set: [String]?
        public var add: [String]?
        public var remove: [String]?
        public init(machines: [MachineRef], set: [String]? = nil, add: [String]? = nil, remove: [String]? = nil) {
            self.machines = machines
            self.set = set
            self.add = add
            self.remove = remove
        }
    }

    struct MachineLabelsResult: Codable, Sendable, Hashable {
        public var changed: Int
    }

    struct MachineSetupRetryRequest: Codable, Sendable, Hashable {
        public var host: MachineRef?
        public var setupId: String?
        public var step: MachineSetupStep.ID?
        /// A guided EC2 set-up (#9952): its instance, and the SSH host key the person verified.
        public var aws: MachineAWSSetupRequest?
        public var trust: String?

        public init(host: MachineRef, step: MachineSetupStep.ID) {
            self.host = host
            self.step = step
        }

        public init(setupId: String) {
            self.setupId = setupId
            self.step = "join"
        }

        /// Re-run of a guided EC2 set-up (#9952): the same operation, from its failed step.
        public init(setupId: String, aws: MachineAWSSetupRequest, trust: String? = nil) {
            self.setupId = setupId
            self.aws = aws
            self.trust = trust
        }
    }

    struct MachineSetupRetryResult: Codable, Sendable, Hashable {
        /// A guided EC2 set-up (#9952): the machine it makes, and how its set-up stands.
        public var setup: MachineSetup?
        public var host: MachineRef?
        public var state: MachineSetupStep.State?
        public var attempt: Int64?
        public var code: ControlCodeShown?
    }

    struct MachineRequest: Codable, Sendable, Hashable {
        public var host: MachineRef
        public var purge: Bool?
        public init(host: MachineRef, purge: Bool? = nil) {
            self.host = host
            self.purge = purge
        }
    }

    /// One row of `clients/connections`: a client connected now.
    struct ClientConnection: Codable, Sendable, Hashable {
        public var client: UUID
        public init(client: UUID) {
            self.client = client
        }
    }

    /// `control/moved`: where the control plane is now, told to a device over the old
    /// bridge link it already trusts. It dials there as itself, with the key it
    /// paired with, which the move gave the control plane (T084–T085).
    struct ControlMoved: Codable, Sendable, Hashable {
        public var url: String
        public var pin: String?
        public var controlKey: Data
        public var name: String
        public init(url: String, pin: String?, controlKey: Data, name: String) {
            self.url = url
            self.pin = pin
            self.controlKey = controlKey
            self.name = name
        }
    }

    /// A notice for one device, as the control plane chose it (T097), which it sends through
    /// APNs or Web Push: the headline sealed to `publicKey` for `device`; no headline is a
    /// withdrawal. `waiting` is the count across the hosts at that moment (#1163).
    struct RelayDelivery: Codable, Sendable, Hashable {
        public var needID: NeedID
        public var device: UUID
        public var publicKey: Data?
        public var headline: Headline?
        public var alert: Bool
        public var waiting: Int?
        public init(needID: NeedID, device: UUID, publicKey: Data? = nil, headline: Headline? = nil, alert: Bool = false,
                    waiting: Int? = nil) {
            self.needID = needID
            self.device = device
            self.publicKey = publicKey
            self.headline = headline
            self.alert = alert
            self.waiting = waiting
        }
    }
}
