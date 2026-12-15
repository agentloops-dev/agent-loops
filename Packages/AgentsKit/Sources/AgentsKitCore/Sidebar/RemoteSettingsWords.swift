import Foundation

/// The words of the Remote's Settings (#9235, "iPhone and iPad (Approved, #9120)"): the Mac's
/// groups as inset groups whose rows open pages, with the locked and failed states.
public enum RemoteSettingsWords {
    /// What the Control plane group's row says.
    public struct ControlPlaneRow: Equatable, Sendable {
        /// The control plane: its address, or the home Mac's name when it runs there.
        public var title: String
        /// "Reached 10:12", or the age of what is shown while it does not answer.
        public var help: String?
        /// Why it failed, when it does not answer: the row's failed state, with Try Again.
        public var failure: String?
    }

    /// The control plane's row: reached (its time), not reached yet, or failed (with the age
    /// of what is shown), named by the same words as the banner (#9237).
    public static func controlPlane(reach: ControlPlaneReach, connected: Bool, needsPairing: Bool,
                                    read: Date?, now: Date = Date(),
                                    calendar: Calendar = .current, locale: Locale = .current) -> ControlPlaneRow {
        let title = reach.onHomeMac ? reach.macNameAtStart : (reach.address ?? "Control plane")
        if needsPairing {
            return ControlPlaneRow(title: title, help: "Not paired. Scan the code on the Mac to connect.")
        }
        if connected {
            let time = read.map { reached($0, calendar: calendar, locale: locale) }
            return ControlPlaneRow(title: title, help: time ?? "Connected")
        }
        let name = reach.onHomeMac ? reach.macNameAtStart : "The control plane"
        return ControlPlaneRow(title: title,
                               help: read.map { LastUpdate.line(since: $0, now: now, calendar: calendar, locale: locale) },
                               failure: "\(name) does not answer.")
    }

    /// "Reached 10:12": when the control plane last answered.
    static func reached(_ read: Date, calendar: Calendar, locale: Locale) -> String {
        var style = Date.FormatStyle(date: .omitted, time: .shortened)
        style.calendar = calendar
        style.locale = locale
        style.timeZone = calendar.timeZone
        return "Reached \(read.formatted(style))"
    }

    /// Who set the policy, when a layer above the person's sets it: the Policy row's locked
    /// state. Nil when the person sets their own rules.
    public static func policyLock(_ state: DaemonAPI.PolicyState?) -> String? {
        guard let state, state.policy != nil || state.stopAll || state.noPolicy else { return nil }
        return "Set by your organisation"
    }

    /// A machine of the project in view, and how many of the project's folders it has.
    public struct ProjectMachine: Equatable, Sendable {
        public var host: MachineRef
        public var folders: Int
    }

    /// The machines of the project in view, each once, in the folders' order (#8952): the
    /// Machines group lists only these.
    public static func projectMachines(_ folders: [DaemonAPI.FolderSummary], project: ProjectWindowKey?) -> [ProjectMachine] {
        guard let project else { return [] }
        var machines: [ProjectMachine] = []
        for folder in folders where project.holds(folder) {
            if let index = machines.firstIndex(where: { $0.host == folder.host }) {
                machines[index].folders += 1
            } else {
                machines.append(ProjectMachine(host: folder.host, folders: 1))
            }
        }
        return machines
    }

    /// A machine row's line: offline in words (#9236), never red.
    public static func machineHelp(offline: Bool, folders: Int) -> String {
        if offline { return "Offline" }
        return folders == 1 ? "1 folder in this project" : "\(folders) folders in this project"
    }
}
