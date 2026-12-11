import AgentsKitCore
import Foundation

/// Which host is on this Mac (058, R11).
///
/// `.mac` used to mean the machine this window is on. A control plane's hosts are
/// just hosts, and the one whose folders this window may open in Finder is the one
/// that reported this Mac's machine id. Before the control plane's list arrives, it is
/// still `.mac`.
enum ThisMacHost {
    /// `hosts` nil: no list yet, so this Mac is `.mac`. A list that names this machine:
    /// that host. Otherwise this Mac is not a host.
    static func resolve(_ hosts: [DaemonAPI.ControlMachine]?, machine: String = MachineID.current) -> MachineRef? {
        guard let hosts else { return .mac }
        return hosts.first(where: { $0.machineID == machine })?.id
    }
}

/// The control plane's last list by id, and the host on this Mac, made once per list (#9501),
/// so a machine row's lookups are O(1). A list that names one id twice keeps the first row, as
/// a search of the list did.
struct ControlPlaneIndex {
    let byID: [MachineRef: DaemonAPI.ControlMachine]
    let thisMac: MachineRef?

    init(_ hosts: [DaemonAPI.ControlMachine]?, machine: String = MachineID.current) {
        byID = Dictionary((hosts ?? []).map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        thisMac = ThisMacHost.resolve(hosts, machine: machine)
    }
}
