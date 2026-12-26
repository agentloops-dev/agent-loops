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
    public static let userGrantMemberHint = "Pick a member to see their machines. Before you tick one, check its fingerprint with the member, on a call or in person: the control plane supplies it and cannot vouch for it. Only your own sessions and sessions on the machines you tick may call."

    /// One member machine's line: its name and the key's fingerprint, in groups of four digits.
    public static func memberMachineLine(_ machine: DaemonAPI.UserConnectorMemberMachine) -> String {
        let digits = Array(machine.fingerprint)
        let groups = stride(from: 0, to: digits.count, by: 4).map { String(digits[$0..<min($0 + 4, digits.count)]) }
        return "\(machine.name.isEmpty ? machine.id : machine.name) · " + groups.joined(separator: " ")
    }

    public static let lockFingerprintTitle = "Your lock's fingerprint"
    public static let lockFingerprintHint = "Tell a project member this fingerprint on a call or in person, not in chat or mail the control plane carries. They pin it before their sessions may call your connectors: the control plane cannot vouch for it."
    public static let lockFingerprintNone = "This machine holds no lock yet, so it has no fingerprint to tell."
    public static let lockPinsTitle = "Owners you trust"
    public static let lockPinsHint = "Pin the fingerprint an owner told you. A call to that owner's connectors from your sessions is refused until you pin it, or when the lock the control plane shows has another fingerprint."
    public static let lockPinsNone = "You have pinned no owner."
    public static let lockPinOwnerLabel = "Owner"
    public static let lockPinNoOwner = "Pick an owner"
    public static let lockPinRootLabel = "Fingerprint the owner told you"
    public static let lockPinAction = "Pin"
    public static let lockPinRefusalsTitle = "Calls refused for a missing or wrong pin"

    /// Why a call was refused for the owner's pin (#10345), with the way to pin.
    public static func lockPinRefusalReason(_ reason: String, owner: String) -> String {
        switch reason {
        case "no-pin": return "you have not pinned \(owner)'s fingerprint. Ask \(owner) for it and pin it above."
        case "wrong-pin": return "the lock the control plane shows for \(owner) has another fingerprint than the one you pinned. Ask \(owner) for the right one and pin it above."
        default: return reason
        }
    }

    /// One refused call's line: the day, the connector and why, with the owner's name.
    public static func lockPinRefusalLine(_ refusal: DaemonAPI.OwnerLockPinRefusal, owner: String) -> String {
        "\(refusal.at.formatted(.iso8601.year().month().day())) · \(refusal.connector) · \(lockPinRefusalReason(refusal.reason, owner: owner))"
    }
    public static let lockUnpinAction = "Remove"

    /// A fingerprint in groups of four digits, to read out and compare.
    public static func fingerprintGroups(_ root: String) -> String {
        let digits = Array(root)
        return stride(from: 0, to: digits.count, by: 4).map { String(digits[$0..<min($0 + 4, digits.count)]) }.joined(separator: " ")
    }

    /// The fingerprint a person typed or pasted: no spaces or colons, lower case; nil unless it is 64 hex digits.
    public static func lockRootInput(_ text: String) -> String? {
        let digits = text.lowercased().filter { !$0.isWhitespace && $0 != ":" }
        return digits.count == 64 && digits.allSatisfy(\.isHexDigit) ? digits : nil
    }

    /// The tool names in what a person typed: split at commas and spaces, no empty or repeated name.
    public static func userGrantTools(_ text: String) -> [String] {
        var seen = Set<String>()
        return text.split(whereSeparator: { $0 == "," || $0.isWhitespace }).map(String.init).filter { seen.insert($0).inserted }
    }

    /// One user connector grant's line: who may call, which tools, and when it ends.
    public static func userGrantLine(_ grant: DaemonAPI.UserConnectorGrant, names: [String: String] = [:]) -> String {
        var parts = ["Callers: " + userGrantCallers(grant, names: names),
                     "Tools: " + (grant.operations.isEmpty ? "No tools" : grant.operations.joined(separator: ", "))]
        if let expires = grant.expires {
            parts.append("Ends " + expires.formatted(.iso8601.year().month().day()))
        }
        return parts.joined(separator: " · ")
    }

    /// The callers of a grant: the owner as "You", and each other member by name with the machines the owner approved.
    public static func userGrantCallers(_ grant: DaemonAPI.UserConnectorGrant, names: [String: String] = [:]) -> String {
        if grant.callers.isEmpty { return "No callers" }
        return grant.callers.map { person in
            if person == grant.owner { return "You" }
            let count = (grant.members ?? []).filter { $0.person == person }.count
            let name = names[person] ?? person
            return count == 0 ? name : "\(name) (\(count) \(count == 1 ? "machine" : "machines"))"
        }.joined(separator: ", ")
    }

    public static let userGrantNoMachineTicked = "Tick at least one machine of this member, or pick No member."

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
        case "no-credential": "No credential on the leader."
        default: "The call was old, sent twice, or not from a chat session."
        }
    }

    /// One refused call's line: the connector and tool, the reason and the day.
    public static func userRefusalLine(_ refusal: DaemonAPI.UserConnectorRefusal) -> String {
        let name = refusal.tool.map { "\(refusal.connector) · \($0)" } ?? refusal.connector
        return "\(refusal.at.formatted(.iso8601.year().month().day())) · \(name) · \(userRefusalReason(refusal.reason))"
    }
}
