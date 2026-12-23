import Foundation

/// The words for Allow, Ask or Off on a connector's tools (#4099), on the Mac window; the web
/// page says the same (`Web/src/model/connectorTools.ts`).
public enum ConnectorToolWords {
    public static func title(_ level: DaemonAPI.ConnectorToolLevel) -> String {
        switch level {
        case .allow: "Allow"
        case .ask: "Ask"
        case .off: "Off"
        }
    }

    /// What a level does, for its help.
    public static func help(_ level: DaemonAPI.ConnectorToolLevel) -> String {
        switch level {
        case .allow: "Agents use it without asking."
        case .ask: "Agents ask you first."
        case .off: "Agents never use it."
        }
    }

    public static let writesTitle = "Tools that write"
    /// The switch's choice when the layer sets nothing for it.
    public static let eachTool = "Each tool's own"
    /// A tool's choice when the layer sets nothing for it, with what applies then.
    public static func byDefault(_ level: DaemonAPI.ConnectorToolLevel) -> String { "Default (\(title(level)))" }
    public static let writesChip = "writes"
    public static let none = "It has no tools."

    /// The level a tool has when its own is cleared: the writes switch for one that writes,
    /// else Ask for one that writes and Allow for one that only reads, never looser than a cap.
    public static func defaultLevel(_ row: DaemonAPI.MCPToolRow, writes: DaemonAPI.ConnectorToolLevel?) -> DaemonAPI.ConnectorToolLevel {
        var level: DaemonAPI.ConnectorToolLevel = row.writes ? (writes ?? .ask) : .allow
        if let cap = row.cap, cap.order > level.order { level = cap }
        return level
    }

    public static let userGrantsTitle = "Your connectors for the project leader"
    public static let userGrantConnectorLabel = "Connector name"
    public static let userGrantToolsLabel = "Tools to allow, separated by commas"
    public static let userGrantAddHint = "The machine you choose becomes the project leader for the connector and signs the grant with its key. Only your own sessions may call. The connector must be hosted on that machine."
    public static let userGrantLeaderLabel = "Leader machine"
    public static let userGrantEndLabel = "End date"
    public static let userGrantEndPast = "The end date has passed."

    /// The machines that may lead (#10338): each machine that answers, with a folder in the project,
    /// the one `first` names (this machine) first, then by name.
    public static func leaderChoices(folders: [DaemonAPI.ProjectFolder], machines: [DaemonAPI.ControlMachine],
                                     first: MachineRef?) -> [DaemonAPI.ControlMachine] {
        let inProject = Set(folders.map(\.machine))
        return machines.filter { inProject.contains($0.id) && $0.answers }.sorted {
            if ($0.id == first) != ($1.id == first) { return $0.id == first }
            return $0.name.localizedStandardCompare($1.name) == .orderedAscending
        }
    }

    /// The last second of `day` in the person's time zone: what an end date means.
    public static func grantEnd(_ day: Date, calendar: Calendar = .current) -> Date {
        calendar.date(bySettingHour: 23, minute: 59, second: 59, of: day) ?? day
    }

    public static let userGrantMemberLabel = "Also allow a member"
    public static let userGrantNoMember = "No member"
    public static let userGrantNoMachines = "This member has no machines."
    public static let userGrantMemberHint = "Pick a member to see their machines. Before you tick one, check its fingerprint with the member, on a call or in person: the control plane supplies it and cannot vouch for it. Only your own and these machines' sessions may call."

    /// One member machine's line: its name and the key's fingerprint, in groups of four digits.
    public static func memberMachineLine(_ machine: DaemonAPI.UserConnectorMemberMachine) -> String {
        let digits = Array(machine.fingerprint)
        let groups = stride(from: 0, to: digits.count, by: 4).map { String(digits[$0..<min($0 + 4, digits.count)]) }
        return "\(machine.name.isEmpty ? machine.id : machine.name) · " + groups.joined(separator: " ")
    }

    /// The tool names in what a person typed: split at commas and spaces, no empty or repeated name.
    public static func userGrantTools(_ text: String) -> [String] {
        var seen = Set<String>()
        return text.split(whereSeparator: { $0 == "," || $0.isWhitespace }).map(String.init).filter { seen.insert($0).inserted }
    }

    /// One user connector grant's line: who may call, which tools, and when it ends.
    public static func userGrantLine(_ grant: DaemonAPI.UserConnectorGrant) -> String {
        var parts = ["Callers: " + (grant.callers.isEmpty ? "No callers" : grant.callers.joined(separator: ", ")),
                     "Tools: " + (grant.operations.isEmpty ? "No tools" : grant.operations.joined(separator: ", "))]
        if let expires = grant.expires {
            parts.append("Ends " + expires.formatted(.iso8601.year().month().day()))
        }
        return parts.joined(separator: " · ")
    }

    public static let callApprovalsTitle = "Call approvals"

    /// One call approval's line: the acting identity, the tool, the destination and where it stands.
    public static func callApprovalLine(_ approval: DaemonAPI.UserConnectorCallApproval) -> String {
        var parts = [approval.caller, approval.operation]
        if let destination = approval.destination { parts.append(destination) }
        parts.append(callApprovalStatus(approval.status))
        return parts.joined(separator: " · ")
    }

    public static func callApprovalStatus(_ status: String) -> String {
        switch status {
        case "pending": return "Waiting for your approval"
        case "approved": return "Approved for this call"
        case "denied": return "Denied"
        case "used": return "Approved and used"
        case "expired": return "Expired"
        default: return status
        }
    }

    /// Why a grant cannot run now: it has ended, or the leader it names is not the leader.
    public static func userGrantRefusal(_ grant: DaemonAPI.UserConnectorGrant, in answer: DaemonAPI.UserConnectorGrants,
                                        now: Date = Date()) -> String? {
        if let expires = grant.expires, expires <= now { return "Refused: this grant has ended." }
        guard let leader = answer.leader else {
            return "Refused: the project has no leader machine now, so a call has nowhere to go."
        }
        if leader.machine != grant.leader.machine {
            return "Refused: another machine leads the project now. Approve this connector on the new leader."
        }
        return nil
    }

    public static let userRefusalsTitle = "Calls the leader refused"

    /// Why the leader refused a call, in the words of the record's reason.
    public static func userRefusalReason(_ reason: String) -> String {
        switch reason {
        case "ended": "The grant had ended."
        case "wrong-leader": "This machine was not the project leader."
        case "not-allowed": "The grant did not cover that caller or tool."
        case "no-grant": "No grant covered the call."
        case "no-leader": "The project had no leader machine."
        case "leader-offline": "The leader machine was offline."
        default: "The call was old, sent twice, or not from a chat session."
        }
    }

    /// One refused call's line: the connector and tool, the reason and the day.
    public static func userRefusalLine(_ refusal: DaemonAPI.UserConnectorRefusal) -> String {
        let name = refusal.tool.map { "\(refusal.connector) · \($0)" } ?? refusal.connector
        return "\(refusal.at.formatted(.iso8601.year().month().day())) · \(name) · \(userRefusalReason(refusal.reason))"
    }
}
