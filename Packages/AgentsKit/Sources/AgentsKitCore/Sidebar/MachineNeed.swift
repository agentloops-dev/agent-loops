import Foundation

/// What a machine needs, as its row under Machines says it in one grey line (#3764). Only the
/// most urgent is said: offline, then stopped, then a set-up that failed, then its capacity
/// (#4748) with every reason, a low disk among them (#8191), then a low disk alone (#3928), then
/// an update, then a runtime's sign-in. The web page's machineNeed picks it the same way.
public enum MachineNeed: Equatable, Sendable {
    case offline
    /// Its provider's workspace is stopped, starting, stopping or failed to start (#691).
    case stopped
    case setupFailed
    /// Its eight steps are running or one failed (#5357): said before all else, since it has not joined yet.
    case settingUp(DaemonAPI.MachineSetup)
    /// Its worst disk that is low or almost full (#3928), on a machine that is not near capacity:
    /// why its icon is red.
    case disk(DiskAlarm)
    /// Near or at capacity (#4748): its icon amber at near and red at full, and every reason
    /// the machine says (#6596), with disk too when a disk is low (#8191).
    case capacity(DaemonAPI.CapacityLevel, [DaemonAPI.CapacityReason] = [])
    case update
    /// The runtimes installed there that are not signed in, by name.
    case signIn([String])

    /// The machine's most urgent need, or nil when it needs nothing. `offline` is whether the
    /// window can ask it now; `row` is the control plane's row, nil for a machine it does not list;
    /// `disks` are its disks that are not OK, as its page says them; `capacity` its level, as
    /// `capacity/changed` last said it, and `capacityReasons` what put it there.
    public static func most(row: DaemonAPI.ControlMachine?, offline: Bool, runtimes: [RuntimeStatus],
                            disks: [DiskAlarm] = [], capacity: DaemonAPI.CapacityLevel? = nil,
                            capacityReasons: [DaemonAPI.CapacityReason] = []) -> MachineNeed? {
        // A warm pool's machine needs nothing of the person: the pool's card has it (#10625).
        if row?.warmPool != nil { return nil }
        if let setup = row?.setup, MachineSetupWords.isSettingUp(setup) { return .settingUp(setup) }
        if offline {
            if let row, let workspace = row.workspace,
               workspace.problem != nil || ["stopped", "starting", "stopping"].contains(row.state) {
                return .stopped
            }
            return row?.state == "failed" ? .setupFailed : .offline
        }
        let disk = DiskSpace.headline(disks.filter { $0.level != .ok }, folders: [])
        // Capacity is the one check (#8191): a low disk is one of its reasons, never a line that hides it.
        if let capacity, capacity != .ok {
            return .capacity(capacity, disk == nil || capacityReasons.contains(.disk) ? capacityReasons : capacityReasons + [.disk])
        }
        if let disk { return .disk(disk) }
        if row?.state == "needsUpdate" { return .update }
        let signIn = runtimes.filter(\.needsSignIn).map(\.runtime.name)
        return signIn.isEmpty ? nil : .signIn(signIn)
    }
}

public extension RuntimeStatus {
    /// Installed but not signed in, as its line on the machine's page says (#3629): the Mac's
    /// runtime refused for its sign-in, or a server's that is not signed in and uses no Mac's.
    var needsSignIn: Bool {
        if case .needsSignIn = availability { return true }
        guard case .available = availability, let signIn else { return false }
        return !signIn.signedIn
    }
}
