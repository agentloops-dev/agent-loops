import Foundation

/// The guided AWS EC2 set-up (#7802, wireframes W1–W6 of epic #7792, gate 2): the words of the
/// Mac's Connect, Choose a machine and Set up steps, and of the provider's card, and the small
/// choices behind them. The web port (#7804) says the same. The Mac offers it when the control
/// plane has providers.aws/2 and machines.aws-setup/1.
public enum AWSSetupWords {
    /// The preset a guided connection uses (#9950): the same as the manual one.
    public static let preset = "aws-ec2-api"
    public static let steps = ["Connect", "Choose a machine", "Set up"]
    public static let defaultTag = "agents"
    public static let defaultUser = "ec2-user"

    // W1: its row in Add a Provider.
    public static let rowSummary = "Use the EC2 instances you have, with a role. Dragon Rider makes no instance."

    // W2: Connect.
    public static let intro = "Dragon Rider puts agents on EC2 instances that you have, and starts and stops them. It makes no instance and changes nothing in IAM."
    public static let keeps = "Keeps the connection"
    public static let keepsHelp = "This machine takes the role and keeps the AWS session. It must reach AWS and, over SSH, the instances."
    public static let noMachine = "Add a machine first. One of your machines keeps the AWS connection: it takes the role, calls EC2 and installs Dragon Rider over SSH."
    public static let account = "AWS account"
    public static let accountPrompt = "123456789012"
    public static let accountHelp = "The 12-digit ID of the account that has the instances."
    public static let region = "Region"
    public static let tagKey = "Tag"
    public static let tagValue = "Tag value"
    public static let tagValuePrompt = "any"
    public static let tagHelp = "Only instances with this tag show, and only they can be started and stopped."
    public static let sshUser = "SSH user"
    public static let continueToRole = "Continue"
    public static let manualInstead = "Use an access key instead (manual)"
    public static let manualLead = "For an account that does not permit roles for this. Dragon Rider keeps an IAM user’s access key on the machine that keeps the connection, and starts and stops tagged instances with it. You add each machine yourself."
    public static let useAccessKey = "Use an Access Key…"

    /// A 12-digit AWS account ID, with spaces and dashes left out.
    public static func accountID(_ typed: String) -> String? {
        let digits = typed.filter { !$0.isWhitespace && $0 != "-" }
        return digits.count == 12 && digits.allSatisfy(\.isASCII) && digits.allSatisfy(\.isNumber) ? digits : nil
    }

    // W2b: the admin hand-off.
    public static func adminTitle(_ attempt: DaemonAPI.ProviderAWSAttempt) -> String {
        "An administrator of account \(attempt.account) makes the role \(attempt.instructions.roleName) in IAM."
    }

    public static func sourceLine(_ attempt: DaemonAPI.ProviderAWSAttempt) -> String {
        let machine = attempt.machineName ?? "The machine"
        switch attempt.sourceMode {
        case "instance_profile":
            return "\(machine) is an EC2 instance: it takes the role with its own instance profile\(attempt.sourcePrincipal.map { " (\($0))" } ?? "")."
        default:
            return "\(machine) is not in AWS: it takes the role as an IAM user whose only right is sts:AssumeRole on this role."
        }
    }

    public static let roleName = "Role name"
    public static let externalID = "External ID"
    public static let trustedEntity = "Trusted entity"
    public static let trustPolicy = "Trust policy"
    public static let permissionsPolicy = "Permissions policy"
    public static let sourcePolicy = "Source policy"
    public static let sourcePolicyHelp = "Attach this to the instance profile’s role, or to the IAM user: its only right is to take the role."
    public static let openConsole = "Open IAM Console"
    public static let copy = "Copy"
    public static let copyAll = "Copy Steps for the Admin"
    public static let roleARN = "Role ARN"
    public static let roleARNPrompt = "arn:aws:iam::123456789012:role/…"
    public static let roleARNHelp = "The administrator gives you the role’s ARN when it is made."
    public static let check = "Check Role"
    public static let checkAgain = "Check Again"
    public static let startAgain = "Start Again"

    /// The steps an admin does, as Copy Steps for the Admin copies them.
    public static func adminSteps(_ attempt: DaemonAPI.ProviderAWSAttempt) -> String {
        let steps = attempt.instructions
        var lines = [
            "In IAM for account \(attempt.account), make the role \(steps.roleName):",
            "1. Trusted entity: custom trust policy:",
            steps.trustPolicy ?? "(the trust policy shows once the IAM user's key is given)",
            "2. Permissions: an inline policy:",
            steps.permissionsPolicy,
            "3. On the source (the carrier's instance profile role, or the IAM user), this policy only:",
            steps.sourcePolicy,
            "4. Give the role's ARN back.",
            "IAM Console: \(steps.consoleUrl)",
        ]
        if attempt.sourceMode == "iam_user" {
            lines.insert("0. Make an IAM user with no console access and one access key; give its key once to the person who connects.", at: 1)
        }
        return lines.joined(separator: "\n")
    }

    public static func expiresLine(_ attempt: DaemonAPI.ProviderAWSAttempt, now: Date = Date()) -> String {
        let minutes = Int((attempt.expiresAt.timeIntervalSince(now) / 60).rounded(.up))
        return minutes <= 0 ? "These steps ended. Start again." : "These steps stay the same for \(minutes) min. Close the sheet and come back to them."
    }

    // W2b: the IAM user's key, for a carrier outside AWS.
    public static func userKeyLead(_ machine: String?) -> String {
        "\(machine ?? "This machine") is not in AWS. An administrator makes an IAM user with no console access and one access key, with only the source policy. You give its key once: it stays on \(machine ?? "this machine")."
    }

    public static let accessKeyID = "Access key ID"
    public static let secretAccessKey = "Secret access key"
    public static let giveKey = "Give Key"
    public static func keyKept(_ machine: String?) -> String {
        "✓ \(machine ?? "The machine") keeps the IAM user’s key. Now make the role with the trust policy below."
    }

    // W2: the check.
    public static func checking(_ machine: String?) -> String {
        "\(machine ?? "The machine") is checking the role: four reads and two dry runs. Nothing changes in AWS."
    }

    /// A check step's name.
    public static func checkName(_ name: String) -> String {
        switch name {
        case "source_identity": "Who the carrier is"
        case "assume_role": "Take the role"
        case "session_identity": "The session’s account"
        case "describe": "List tagged instances"
        case "start_dry_run": "Start, as a dry run"
        case "stop_dry_run": "Stop, as a dry run"
        default: name
        }
    }

    /// What a check step's state shows as: its symbol and words.
    public static func checkLine(_ check: DaemonAPI.ProviderAWSCheck) -> String {
        var line = check.state == "passed" ? "Passed" : check.state == "skipped" ? "Skipped" : "Failed"
        if let detail = check.detail, !detail.isEmpty { line += " · " + detail }
        if check.state == "failed", let action = check.action, !action.isEmpty { line += " · needs \(action)" }
        return line
    }

    /// What a refusal offers next.
    public enum Fix: Equatable, Sendable { case checkAgain, startAgain, other }

    /// A failed check's words and its one fix, by the attempt's reason (W2 failed states).
    public static func refusal(reason: String?, problem: String?, attempt: DaemonAPI.ProviderAWSAttempt?) -> (text: String, fix: Fix) {
        let machine = attempt?.machineName ?? "The machine"
        let role = attempt?.instructions.roleName ?? "the role"
        let words = problem.flatMap { $0.isEmpty ? nil : $0 }
        switch reason {
        case "trust_denied":
            return ("AWS did not let \(machine) take \(role). Check the trust policy names the source and the external ID exactly, then Check Again.", .checkAgain)
        case "source_invalid":
            // The failed check says AWS's words; this says what to do.
            return attempt?.sourceMode == "iam_user"
                ? ("\(machine) could not use the IAM user’s key. Give the key again, as the administrator made it.", .checkAgain)
                : ("\(machine) could not read its own AWS identity: check its instance profile, then Check Again.", .checkAgain)
        case "account_mismatch":
            return (words ?? "The role is in another account than \(attempt?.account ?? "the one you chose").", .startAgain)
        case "needs_permission":
            let action = attempt?.checks?.first { $0.state == "failed" && $0.action != nil }?.action
            return (action.map { "The role cannot do \($0). Add it to the permissions policy, then Check Again." }
                ?? words ?? "The role is missing a permission. Add it, then Check Again.", .checkAgain)
        case "unreachable":
            return (words ?? "\(machine) cannot reach AWS. Check its network, then Check Again.", .checkAgain)
        case "carrier_offline":
            return ("\(machine), which keeps the connection, is offline. Check Again when it is back.", .checkAgain)
        case "duplicate":
            return (words ?? "Another provider already connects this account, region and tag.", .other)
        case "expired":
            return ("These steps waited more than 30 minutes and ended. Start again: the role can stay.", .startAgain)
        case "cancelled":
            return ("This connection was cancelled. Start again.", .startAgain)
        default:
            return (words ?? "AWS did not accept the role. Check Again.", .checkAgain)
        }
    }

    // W2: checked.
    public static func checked(_ aws: DaemonAPI.ProviderAWS) -> String {
        "✓ Account \(aws.account) · \(aws.region) · tag \(tag(aws.tagKey, aws.tagValue)) · \(rights(aws))"
    }

    /// What the role may do, and what it may not.
    public static func rights(_ aws: DaemonAPI.ProviderAWS) -> String {
        let can = ["list", "start", "stop"].filter(aws.can)
        let all = can.isEmpty ? "no EC2 action" : can.joined(separator: ", ")
        return "can \(all); cannot make, terminate or change instances, keys or security groups"
    }

    public static func tag(_ key: String, _ value: String?) -> String {
        guard let value, !value.isEmpty else { return key }
        return "\(key)=\(value)"
    }

    // W3: Choose a machine.
    public static let yourInstances = "Your instances"
    public static let makesNone = "This release makes no instance. Tag an instance in AWS to see it here."
    public static func reading(_ aws: DaemonAPI.ProviderAWS?) -> String {
        "Reading instances with tag \(aws.map { tag($0.tagKey, $0.tagValue) } ?? defaultTag)…"
    }

    public static func empty(_ aws: DaemonAPI.ProviderAWS) -> String {
        "No instance in \(aws.region) has the tag \(tag(aws.tagKey, aws.tagValue)). Add the tag to an EBS-backed instance in AWS, then Check Again."
    }

    public static let limited = "More than 500 instances have this tag. Connect again with a tag value to see fewer."
    public static let more = "More Instances"
    public static let tryAgain = "Try Again"
    public static let reconnect = "Reconnect…"
    public static let openEC2 = "Open EC2 Console"

    /// A row's line: its ID, type, state and address, or why it cannot be set up.
    public static func instanceLine(_ instance: DaemonAPI.ProviderAWSInstance) -> String {
        var parts = [instance.instanceId]
        if let type = instance.instanceType { parts.append(type) }
        parts.append(stateWords(instance.state))
        if let why = unusable(instance) {
            parts.append(why)
        } else if let address = instance.publicIp ?? instance.privateIp {
            parts.append(address)
        }
        return parts.joined(separator: " · ")
    }

    public static func stateWords(_ state: String) -> String {
        switch state {
        case "pending": "starting"
        case "shutting-down": "terminating"
        default: state
        }
    }

    /// Why a row cannot be chosen, or nil when it can.
    public static func unusable(_ instance: DaemonAPI.ProviderAWSInstance) -> String? {
        switch instance.eligibility {
        case "eligible", "enrolled": nil
        case "linked": "Added as \(instance.machineName ?? "a machine")"
        case "transitional": "wait, then refresh"
        case "instance_store": "instance store: Dragon Rider cannot stop and start it"
        case "gone": "terminated"
        default: instance.eligibility
        }
    }

    public static func title(_ instance: DaemonAPI.ProviderAWSInstance) -> String {
        instance.name.flatMap { $0.isEmpty ? nil : $0 } ?? instance.instanceId
    }

    /// The primary for the chosen row: Set Up, Start and Set Up, or Link.
    public static func primary(_ instance: DaemonAPI.ProviderAWSInstance?) -> String {
        guard let instance else { return "Set Up" }
        if instance.eligibility == "enrolled" { return "Link" }
        return instance.state == "stopped" ? "Start and Set Up" : "Set Up"
    }

    public static func linkLine(_ instance: DaemonAPI.ProviderAWSInstance) -> String {
        "\(title(instance)) is already your machine \(instance.machineName ?? ""). Link keeps its trust: no install, no digits."
    }

    /// Why a read gave no page, by its reason.
    public static func pageProblem(_ page: DaemonAPI.ProviderAWSInstances, machine: String?) -> String? {
        guard let reason = page.reason else { return nil }
        switch reason {
        case "throttled":
            return "AWS asked Dragon Rider to slow down. The list reads again in \(page.retryAfterSeconds ?? 30) s."
        case "needs_permission":
            return "The role cannot list instances any more (ec2:DescribeInstances). The last list stays."
        case "disconnected":
            return "AWS no longer lets \(machine ?? "the machine") take the role. Reconnect to list instances."
        case "carrier_offline":
            return "\(machine ?? "The machine") keeps the AWS connection and is offline. The last list stays."
        case "expired":
            return "The list changed since it was read. Try Again."
        default:
            return page.problem ?? "AWS did not answer. The last list stays."
        }
    }

    /// Whether a read's reason needs Reconnect…, not Try Again.
    public static func needsReconnect(_ reason: String?) -> Bool { reason == "disconnected" }

    // W3: the cost, before Start.

    /// Approximate on-demand list prices in US dollars an hour for common Linux instance types,
    /// in US East (N. Virginia) (Decided at gate 2: a small bundled table; the role has no
    /// Pricing API right).
    static let hourly: [String: Double] = [
        "t3.micro": 0.0104, "t3.small": 0.0208, "t3.medium": 0.0416, "t3.large": 0.0832, "t3.xlarge": 0.1664,
        "t3.2xlarge": 0.3328, "t4g.micro": 0.0084, "t4g.small": 0.0168, "t4g.medium": 0.0336, "t4g.large": 0.0672,
        "t4g.xlarge": 0.1344, "t4g.2xlarge": 0.2688, "m7i.large": 0.1008, "m7i.xlarge": 0.2016,
        "m7i.2xlarge": 0.4032, "m7g.large": 0.0816, "m7g.xlarge": 0.1632, "m7g.2xlarge": 0.3264,
        "c7i.large": 0.0893, "c7i.xlarge": 0.1785, "c7g.large": 0.0725, "c7g.xlarge": 0.145,
    ]

    public static let pricesPage = URL(string: "https://aws.amazon.com/ec2/pricing/on-demand/")!

    /// The cost box before Start and Set Up: who pays, and about how much when the type is known.
    public static func cost(_ instance: DaemonAPI.ProviderAWSInstance, account: String) -> String {
        let pays = "AWS bills account \(account) while \(title(instance)) runs, and for its disks while it is stopped."
        guard let type = instance.instanceType, let price = hourly[type] else { return pays }
        let each = price.formatted(.currency(code: "USD").precision(.fractionLength(2...4)))
        return "\(type) costs about \(each) an hour on demand in US East (N. Virginia); other regions and disks differ. " + pays
    }

    public static func startNote(_ instance: DaemonAPI.ProviderAWSInstance) -> String {
        "\(title(instance)) is stopped. Start and Set Up starts it first."
    }

    // W4: Set up.
    public static let startStep = "Start instance"
    public static func startLine(_ start: DaemonAPI.MachineAWSSetupStart?) -> String {
        switch start?.state {
        case .running: "Starting; AWS shows it running in a minute or two"
        case .done: "Running"
        case .failed: start?.error ?? "AWS did not start it"
        default: "Waiting"
        }
    }

    public static func trustTitle(_ instance: String) -> String { "Is this \(instance)’s SSH host key?" }
    public static func trustLine(_ fingerprint: String) -> String {
        "The carrier read this key from the instance: \(fingerprint). Compare it with the key in the instance’s system log (EC2 Console ▸ Actions ▸ Monitor ▸ Get system log). Trust it only when they are the same."
    }

    public static let trust = "Trust and Go On"
    public static let rerun = "Re-run"
    public static let close = "Close"
    public static let closeNote = "You can close this: the set-up goes on, and the provider’s card shows it."
    public static let cancelSetup = "Cancel Set-up"
    public static func cancelTitle(_ name: String) -> String { "Cancel the set-up of \(name)?" }
    public static func cancelMessage(_ name: String, running: Bool) -> String {
        running
            ? "Dragon Rider stops the set-up. \(name) stays running, and AWS bills for it while it runs: stop it in the EC2 Console if you do not want it. Dragon Rider never terminates it."
            : "Dragon Rider stops the set-up. \(name) stays as it is. Dragon Rider never terminates it."
    }

    public static let keepRunning = "Cancel and Keep It Running"
    public static let keepAsIs = "Cancel Set-up"
    public static let continueSetup = "Continue Set-up"
    public static func cancelled(_ name: String) -> String { "Set-up of \(name) was cancelled. The instance stays as it was." }
    public static func failedNote(_ name: String) -> String {
        "\(name) stays as it is: Dragon Rider changes no security group and adds no key. Fix it in AWS, then Re-run."
    }

    public static func ready(_ name: String) -> String { "\(name) is ready." }
    public static let readyLine = "Agents can work on it now. Dragon Rider starts it again when a session needs it, and can stop it when it is idle."
    public static let linked = "Linked. It keeps its trust."
    public static let addAnother = "Set Up Another Instance"
    public static let done = "Done"
    public static let showMachine = "Show Machine"

    /// The EC2 Console's page for one instance.
    public static func instancePage(region: String, instance: String) -> URL? {
        URL(string: "https://\(region).console.aws.amazon.com/ec2/home?region=\(region)#InstanceDetails:instanceId=\(instance)")
    }

    // W6: the card.
    public static let connectedChip = "Connected"

    public static func chip(_ aws: DaemonAPI.ProviderAWS, machineOffline: Bool) -> String {
        if machineOffline { return "Offline" }
        switch aws.state {
        case "connected": return connectedChip
        case "disconnected": return "Disconnected"
        case "needs_permission": return "Needs you"
        case "carrier_offline": return "Offline"
        case "unreachable": return "Unreachable"
        default: return "Checking"
        }
    }

    /// "Account 123456789012 · us-east-1 · tag agents · role AgentLoopsEC2-agents"
    public static func accountLine(_ aws: DaemonAPI.ProviderAWS) -> String {
        let role = aws.roleArn.split(separator: "/").last.map(String.init) ?? aws.roleArn
        return "Account \(aws.account) · \(aws.region) · tag \(tag(aws.tagKey, aws.tagValue)) · role \(role)"
    }

    public static func note(_ aws: DaemonAPI.ProviderAWS, machine: String?, machineOffline: Bool) -> String? {
        if machineOffline || aws.state == "carrier_offline" {
            return "\(machine ?? "The machine") keeps the AWS connection and is offline. Instances cannot start or stop until it is back."
        }
        switch aws.state {
        case "disconnected":
            return "AWS no longer lets \(machine ?? "the machine") take the role: the trust, the external ID or the IAM user’s key changed. Fix it in IAM, or Reconnect."
        case "needs_permission":
            let missing = ["start", "stop"].filter { !aws.can($0) }.map { "ec2:\($0.capitalized)Instances" }
            return missing.isEmpty
                ? "AWS refused an action the role needs. The rest works."
                : "The role cannot do \(missing.joined(separator: " or ")). The rest works: add it in IAM, then Reconnect."
        case "unreachable":
            return "\(machine ?? "The machine") cannot reach AWS. The last list stays."
        default:
            return nil
        }
    }

    /// The card's note for a manual aws-ec2-api provider (W2c): Use a Role… converts it in place.
    public static let useRole = "Use a Role…"
    public static let useRoleNote = "This provider uses an access key. Use a role instead: its machines and links stay."

    /// Remove's note (Decided at gate 2).
    public static func removeNote(_ aws: DaemonAPI.ProviderAWS, machine: String?) -> String {
        "Dragon Rider forgets the connection on \(machine ?? "its machine"). The instances and machines stay, with no start or stop. Dragon Rider changes nothing in IAM: delete the role \(aws.roleArn.split(separator: "/").last.map(String.init) ?? "") there, and revoke its sessions for an urgent cut-off."
    }

    public static let revokeSessions = URL(string: "https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_use_revoke-sessions.html")!

    /// The provider's name.
    public static func providerName(account: String, region: String) -> String { "AWS \(account) \(region)" }

    /// A guided AWS EC2 provider: one with an AWS connection.
    public static func isGuided(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        provider.aws != nil && provider.preset == preset
    }

    /// A manual aws-ec2-api provider that Use a Role… can convert.
    public static func isManual(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        provider.aws == nil && provider.preset == preset
    }
}
