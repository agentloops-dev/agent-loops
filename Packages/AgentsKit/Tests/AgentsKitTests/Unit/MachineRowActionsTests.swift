import Foundation
import Testing
@testable import AgentsKitCore

/// A machine's row under Machines (#3973): its dot, its menu and swipes, and Delete's question.
/// The web page's machineRow is tested with the same cases (#3974).
@Suite("A machine's row, in the sidebar")
struct MachineRowActionsTests {
    private func row(_ state: String, workspace: Bool = true, canStart: Bool = true,
                     canStop: Bool = true) -> DaemonAPI.ControlMachine {
        var row = DaemonAPI.ControlMachine(id: MachineRef(rawValue: "devbox"), name: "devbox", platform: "linux", version: "0.17",
                                           state: state, reach: "direct", machineID: nil)
        if workspace {
            row.workspace = DaemonAPI.MachineWorkspace(provider: ProviderID(rawValue: "do"), providerName: "DigitalOcean",
                                                       workspace: "w", workspaceName: "w", workspaceState: state,
                                                       canStart: canStart, canStop: canStop)
        }
        return row
    }

    @Test func theDotSaysOnlyTheMachinesOwnState() {
        #expect(MachineDot.of(row("online"), online: true, starting: false) == .online)
        #expect(MachineDot.of(row("starting"), online: false, starting: false) == .busy)
        #expect(MachineDot.of(row("stopped"), online: false, starting: true) == .busy)
        #expect(MachineDot.of(row("stopped"), online: false, starting: false) == .stopped)
        #expect(MachineDot.of(row("offline", workspace: false), online: false, starting: false) == .offline)
        #expect(MachineDot.of(row("needsUpdate"), online: true, starting: false) == .attention)
        #expect(MachineDot.of(nil, online: true, starting: false) == .online)
    }

    @Test func aMadeMachineStartsStopsAndDeletes() {
        #expect(MachineRowActions.of(row("stopped"), isThisMac: false) == MachineRowActions(start: true, delete: true))
        #expect(MachineRowActions.of(row("online"), isThisMac: false) == MachineRowActions(stop: true, delete: true))
        #expect(MachineRowActions.of(row("starting"), isThisMac: false) == MachineRowActions(delete: true))
        #expect(MachineRowActions.of(row("online", canStop: false), isThisMac: false) == MachineRowActions(delete: true))
    }

    /// An unclaimed warm pool machine is the pool's (#10625): its row offers nothing, its picker leaves it out,
    /// and it says its pool, never the claim's steps (#7110).
    @Test func aWarmPoolMachineIsThePools() {
        var held = row("online")
        held.warmPool = DaemonAPI.MachineWarmPool(pool: "pool1", name: "dev", state: "ready")
        held.setup = nil
        #expect(MachineRowActions.of(held, isThisMac: false) == MachineRowActions())
        #expect(!held.pickable)
        #expect(MachinePickerChoice.sections([held, row("online")], pinned: [], recent: []).flatMap(\.machines).count == 1)
        let ready = MachineSetupWords.status(nil, online: true, warmPool: held.warmPool)
        #expect(ready == MachineSetupWords.Status(text: "Ready in warm pool dev", kind: .pooled))
        held.warmPool?.state = "setting-up"
        #expect(MachineSetupWords.status(nil, online: true, warmPool: held.warmPool).text == "Setting up in warm pool dev")
        held.warmPool?.state = "making"
        #expect(MachineSetupWords.status(nil, online: false, warmPool: held.warmPool).text == "Being made for warm pool dev")
    }

    private func provider(_ id: String, _ workspaces: [DaemonAPI.MachineInfo],
                          capabilities: [String] = ["create", "delete"]) -> DaemonAPI.ProviderSummary {
        DaemonAPI.ProviderSummary(id: ProviderID(rawValue: id), name: id.capitalized, kind: "command",
                                  capabilities: capabilities, workspaces: workspaces)
    }

    /// A machine New Machine made has a row until it joins (#4610): Making… while the control
    /// plane waits, the reason once it gave up; none once linked, or once a machine of its name is here.
    @Test func aMadeMachineHasARowUntilItJoins() throws {
        let making = DaemonAPI.MachineInfo(id: "ws-1", name: "machine-1", state: "starting", joining: true)
        let gaveUp = DaemonAPI.MachineInfo(id: "ws-2", name: "machine-2", state: "running",
                                           notJoined: "Made at Do, but it didn’t join in 10 minutes.")
        let linked = DaemonAPI.MachineInfo(id: "ws-3", name: "machine-3", state: "running",
                                           host: MachineRef(rawValue: "h3"), joining: true)
        let joinedByName = DaemonAPI.MachineInfo(id: "ws-4", name: "machine-4", state: "running", joining: true)
        let rows = MachineMaking.rows([provider("do", [gaveUp, making, linked, joinedByName])], hostNames: ["machine-4"])
        #expect(rows.map(\.name) == ["machine-1", "machine-2"])
        let still = try #require(rows.first)
        let gone = try #require(rows.last)
        #expect(!still.joinable && !gone.joinable)
        #expect(gone.failed())
        #expect(still.line == "Making…")
        #expect(still.notJoined == nil)
        #expect(gone.line == "Made at Do, but it didn’t join in 10 minutes.")
        #expect(gone.id == "do/ws-2")
        #expect(gone.deleteMessage == "Do deletes machine-2. Nothing was installed on it, so there is nothing to back up.")
    }

    /// A machine a warm pool holds has no row (#5366): nobody owns it until a claim.
    @Test func aPoolsMachineHasNoRow() {
        let pooled = DaemonAPI.MachineInfo(id: "dev-large-f00196", name: "dev-large-f00196", state: "running")
        let mine = DaemonAPI.MachineInfo(id: "ws-1", name: "machine-1", state: "starting", joining: true)
        let rows = MachineMaking.rows([provider("do", [pooled, mine])], hostNames: [], pools: ["Dev large"])
        #expect(rows.map(\.name) == ["machine-1"])
    }

    /// Every machine the person has shows, also one Agents did not make (#4978): grey and *Not
    /// joined*, after the ones being made, and a click joins it; a failed make is red with why.
    @Test func aMachineAgentsDidNotMakeShowsNotJoined() throws {
        let making = DaemonAPI.MachineInfo(id: "ws-1", name: "machine-1", state: "starting", joining: true)
        let running = DaemonAPI.MachineInfo(id: "cs-1", name: "alpha", state: "running", ssh: "cs.cs-1.main", tunnel: true)
        let stopped = DaemonAPI.MachineInfo(id: "cs-2", name: "beta", state: "stopped", ssh: "cs.cs-2.main")
        let noSSH = DaemonAPI.MachineInfo(id: "cs-3", name: "gamma", state: "running")
        var failed = DaemonAPI.MachineInfo(id: "failed-x", name: "x", state: "failed")
        failed.reason = "No quota."
        let rows = MachineMaking.rows([provider("codespaces", [stopped, noSSH, failed, running, making])], hostNames: [])
        #expect(rows.map(\.name) == ["machine-1", "x", "alpha", "beta", "gamma"])
        let alpha = try #require(rows.first { $0.name == "alpha" })
        let beta = try #require(rows.first { $0.name == "beta" })
        let gamma = try #require(rows.first { $0.name == "gamma" })
        #expect(alpha.joinable && alpha.canJoin && alpha.tunnel)
        #expect(alpha.line == "Not joined")
        #expect(alpha.joinHint == "Joins alpha")
        #expect(beta.line == "Stopped, not joined")
        #expect(beta.joinHint == "Starts beta and joins it")
        #expect(!gamma.canJoin)
        #expect(gamma.joinHint == nil)
        #expect(gamma.line.hasPrefix("Not joined. Codespaces gives no ssh destination"))
        #expect(!alpha.failed())
        #expect(alpha.deleteMessage == "Codespaces deletes alpha and its disk. It never joined Agents, so it has no backup: "
            + "work on it that is not pushed is lost.")
    }

    /// A make that failed is in Machines (#7785): red with why, no join, and Delete drops only
    /// its row, also when the provider can't delete (#6078). A DigitalOcean machine that did
    /// not join has Retry.
    @Test func aFailedMakeAndARetryAreInMachines() throws {
        var failed = DaemonAPI.MachineInfo(id: "failed-x", name: "x", state: "failed")
        failed.reason = "No quota."
        var pending = DaemonAPI.MachineInfo(id: "ws-2", name: "machine-2", state: "running", notJoined: "It didn’t join.")
        pending.setupId = "setup-1"
        var digitalOcean = provider("do", [failed, pending], capabilities: [])
        digitalOcean.preset = "digitalocean-api"
        let rows = MachineMaking.rows([digitalOcean], hostNames: [])
        let x = try #require(rows.first { $0.name == "x" })
        #expect(x.madeNothing && x.failed() && !x.canJoin && x.joinHint == nil)
        #expect(x.line == "Couldn’t make it: No quota.")
        #expect(x.canDelete())
        #expect(x.deleteMessage == "Only its row goes: Do never made it, so nothing is deleted there.")
        #expect(x.retrySetup == nil)
        #expect(try #require(rows.first { $0.name == "machine-2" }).retrySetup == "setup-1")
        // Retry is DigitalOcean's only.
        var other = provider("cws", [pending])
        other.preset = "coder-api"
        #expect(MachineMaking.rows([other], hostNames: []).first?.retrySetup == nil)
    }

    /// Delete is on a row the control plane gave up on and on one that never joined, never
    /// on one New Machine still makes, nor while a join runs.
    @Test func deleteIsOnEveryRowThatIsNotBeingMade() throws {
        let making = DaemonAPI.MachineInfo(id: "ws-1", name: "machine-1", state: "starting", joining: true)
        let gaveUp = DaemonAPI.MachineInfo(id: "ws-2", name: "machine-2", state: "running", notJoined: "It didn’t join.")
        let alpha = DaemonAPI.MachineInfo(id: "cs-1", name: "alpha", state: "running", ssh: "cs.cs-1.main")
        let gamma = DaemonAPI.MachineInfo(id: "cs-3", name: "gamma", state: "running")
        let rows = MachineMaking.rows([provider("codespaces", [making, gaveUp, alpha, gamma])], hostNames: [])
        func row(_ name: String) throws -> MachineMaking { try #require(rows.first { $0.name == name }) }
        #expect(try !row("machine-1").canDelete())
        #expect(try row("machine-2").canDelete())
        #expect(try row("alpha").canDelete())
        #expect(try row("gamma").canDelete())
        #expect(try !row("alpha").canDelete(.joining(step: nil)))
        #expect(try row("alpha").canDelete(.failed("no")))
        #expect(try row("alpha").canDelete(.needsTrust("SHA256:abc")))
        // A provider that can't delete offers no Delete.
        let cannot = MachineMaking.rows([provider("cws", [alpha], capabilities: [])], hostNames: [])
        #expect(cannot.map { $0.canDelete() } == [false])
    }

    /// A click's join says how it goes, and why it failed, on the row (#4978).
    @Test func aJoinSaysHowItGoes() throws {
        let stopped = DaemonAPI.MachineInfo(id: "cs-2", name: "beta", state: "stopped", ssh: "cs.cs-2.main")
        let beta = try #require(MachineMaking.rows([provider("codespaces", [stopped])], hostNames: []).first)
        #expect(beta.line(.joining(step: nil)) == "Joining…")
        #expect(beta.line(.joining(step: "connect")) == "Starting it and connecting…")
        #expect(beta.line(.joining(step: "setUp")) == "Installing Agents…")
        #expect(beta.line(.failed("ssh: connection refused")) == "Didn’t join: ssh: connection refused")
        #expect(beta.failed(.failed("no")))
        #expect(!beta.failed(.joining(step: nil)))
        #expect(MachineJoin.joining(step: "start").isJoining)
        #expect(beta.line(.needsTrust("SHA256:abc")) == "Its ssh host key is new to the control plane: SHA256:abc")
        #expect(MachineJoin.needsTrust("SHA256:abc").fingerprint == "SHA256:abc")
        #expect(!beta.failed(.needsTrust("SHA256:abc")))
        #expect(beta.icon() == .stopped)
        #expect(beta.icon(.joining(step: nil)) == .busy)
        #expect(beta.icon(.failed("no")) == .failure)
    }

    @Test func aRegisteredMachineIsOnlyRemoved() {
        #expect(MachineRowActions.of(row("online", workspace: false), isThisMac: false) == MachineRowActions(remove: true))
    }

    @Test func thisMacOffersNothing() {
        #expect(MachineRowActions.of(row("online"), isThisMac: true) == MachineRowActions())
        #expect(MachineRowActions.of(nil, isThisMac: false) == MachineRowActions())
    }

    @Test func deleteSaysHowManySessionsStop() {
        #expect(MachineRowActions.deleteMessage(row("online"), sessions: 0) == "DigitalOcean deletes this machine and its disk.")
        #expect(MachineRowActions.deleteMessage(row("online"), sessions: 1)
                == "DigitalOcean deletes this machine and its disk. 1 session on it stops.")
        #expect(MachineRowActions.deleteMessage(row("online"), sessions: 2)
                == "DigitalOcean deletes this machine and its disk. 2 sessions on it stop.")
    }

    @Test func deleteNamesTheWorktreesWithWorkNotPushed() {
        let work = DaemonAPI.UnpushedWork(folder: URL(fileURLWithPath: "/src/Agents"), worktree: URL(fileURLWithPath: "/src/Agents/wt"),
                                          branch: "agents/fix-3928", ahead: 3)
        let preview = DaemonAPI.StartedMachinePreview(host: MachineRef(rawValue: "devbox"), name: "devbox", state: "online",
                                                      unpushed: [work])
        #expect(MachineRowActions.deleteMessage(row("online"), sessions: 0, preview: preview)
                == "DigitalOcean deletes this machine and its disk. 1 worktree has work not pushed, which is lost:\n"
                + "Agents · agents/fix-3928 (3 commits not pushed)")
        #expect(MachineRowActions.deleteMessage(row("online"), sessions: 0, asking: true)
                == "DigitalOcean deletes this machine and its disk. Asking devbox what work on it is not pushed…")
        let offline = DaemonAPI.StartedMachinePreview(host: MachineRef(rawValue: "devbox"), name: "devbox", state: "stopped",
                                                      unknown: "devbox is not online, so it could not be asked.")
        #expect(MachineRowActions.deleteMessage(row("stopped"), sessions: 0, preview: offline)
                == "DigitalOcean deletes this machine and its disk. devbox is not online, so it could not be asked.")
    }

    @Test func theIconSaysTheStateMostUrgentFirst() {
        #expect(MachineIcon.of(.online, diskLow: false) == .accent)
        #expect(MachineIcon.of(.busy, diskLow: true) == .busy)
        #expect(MachineIcon.of(.offline, diskLow: false) == .failure)
        #expect(MachineIcon.of(.online, diskLow: true) == .failure)
        #expect(MachineIcon.of(.attention, diskLow: true) == .failure)
        #expect(MachineIcon.of(.attention, diskLow: false) == .attention)
        #expect(MachineIcon.of(.stopped, diskLow: false) == .stopped)
    }

    @Test func theIconsShapeSaysTheKind() {
        #expect(MachineIcon.symbol(isThisMac: true, row: row("online")) == "laptopcomputer")
        #expect(MachineIcon.symbol(isThisMac: false, row: row("online")) == "cloud")
        #expect(MachineIcon.symbol(isThisMac: false, row: row("online", workspace: false)) == "server.rack")
    }
}
