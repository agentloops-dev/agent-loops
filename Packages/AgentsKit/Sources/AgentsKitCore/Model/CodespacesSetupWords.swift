import Foundation

/// The guided GitHub Codespaces set-up (#7789; the #7786 data model and the #7788 wireframes
/// W1–W6): the words of the Mac's Connect, Choose a machine and Set up steps, and of the
/// provider's card, with the small choices behind them. The web port (#7790) says the same.
/// The Mac offers it when the control plane has providers.codespaces/1.
public enum CodespacesSetupWords {
    public static let preset = "codespaces-api"
    public static let flow = "device"
    public static let steps = ["Connect", "Choose a machine", "Set up"]
    /// Where the person installs Agent Loops Dev on their account or an organization (#9738).
    public static let installPage = URL(string: "https://github.com/apps/agent-loops-dev/installations/new")!
    /// Where the person sees and revokes the App's grant.
    public static let applicationsPage = URL(string: "https://github.com/settings/apps/authorizations")!
    /// The person's codespaces on GitHub.
    public static let codespacesPage = URL(string: "https://github.com/codespaces")!

    // W1: its row in Add a Provider.
    public static let rowSummary = "Connect GitHub; Dragon Rider makes the codespace."

    // MARK: W2 Connect

    public static let intro = "Dragon Rider makes codespaces for your agents, and starts and stops them."
    public static let connectLine = "Connect your GitHub account. GitHub shows a code page: sign in, type the code, and choose Authorize."
    public static let asksFor = "Dragon Rider asks for Codespaces only: no code, no keys."
    public static let keeps = "Keeps the connection"
    public static let keepsHelp = "The GitHub token stays on this machine, which also runs gh for the codespaces."
    public static let noMachine = "Add a machine first. The GitHub connection stays on one of your machines, and that machine runs gh for the codespaces."
    public static let noMachineHelp = "Connect GitHub… is off until a machine is online."
    public static let connect = "Connect GitHub…"
    public static let otherWay = "Use a Token or the GitHub CLI…"
    public static let otherWayLine = "For an organization that does not allow GitHub Apps: a classic token with the codespace scope, or gh signed in on the machine."
    public static let typeCode = "Type this code on GitHub:"
    public static let copyAndOpen = "Copy Code and Open GitHub"
    public static let waiting = "Waiting for GitHub…"
    public static let useIt = "Use It"

    /// The line under the code: when it ends, in minutes.
    public static func waitingHelp(expiresAt: Date?, now: Date = .now) -> String {
        guard let expiresAt else { return "Finish in your browser, then come back here." }
        let minutes = max(0, Int((expiresAt.timeIntervalSince(now) / 60).rounded(.up)))
        if minutes <= 1 { return "Finish in your browser, then come back here. The code ends in less than a minute." }
        return "Finish in your browser, then come back here. The code ends in \(minutes) min."
    }

    /// The code as GitHub gives it, such as WDJB-MJHT; nil when there is none.
    public static func code(_ started: DaemonAPI.ProviderOAuthStarted?) -> String? {
        guard let code = started?.userCode?.trimmingCharacters(in: .whitespaces), !code.isEmpty else { return nil }
        return code
    }

    /// The seconds to wait before the next providers/oauthFinish after a pending answer: GitHub's
    /// interval, at least 1 s and at most 30 s. The call itself waits up to 50 s on the carrier.
    public static func pause(_ started: DaemonAPI.ProviderOAuthStarted?) -> Int {
        min(30, max(1, started?.interval ?? 5))
    }

    /// Whether the code has ended, so a pending answer is not worth asking again.
    public static func ended(_ started: DaemonAPI.ProviderOAuthStarted?, now: Date = .now) -> Bool {
        guard let until = started?.expiresAt else { return false }
        return until <= now
    }

    /// The provider's name.
    public static let providerName = "GitHub Codespaces"

    /// What a refused Connect says (W2b), or nil for `pending`, which is no failure.
    public static func refusal(reason: String?, words: String) -> String? {
        switch reason {
        case "pending": nil
        case "denied": "GitHub did not connect: you chose Cancel on GitHub."
        case "expired": "That code ended before GitHub had your answer. Connect again for a new code."
        case "scope_missing": "GitHub gave Dragon Rider less than it needs. Connect again, and approve each permission it asks for."
        case "disconnected": disconnected
        default: words
        }
    }

    // MARK: W2c The install hand-off

    public static let notInstalledTitle = "Install Agent Loops Dev on your account."
    public static let notInstalledLine = "You authorized Agent Loops Dev, but it is not installed on your account or an organization, so GitHub makes no codespace yet. Install it on the repositories for your agents, then check again."
    public static let notInstalledOrg = "For an organization’s repositories, an owner of the organization installs it. Send them the link."
    public static let installOnGitHub = "Install on GitHub"
    public static let copyLink = "Copy Link"
    public static let checkAgain = "Check Again"
    public static let stillNotInstalled = "GitHub still has no installation of Agent Loops Dev for you. Install it, then check again."

    /// "✓ Signed in to GitHub as alexec"
    public static func signedIn(_ credential: DaemonAPI.ProviderCredential?) -> String {
        guard let login = credential?.account, !login.isEmpty else { return "✓ Signed in to GitHub" }
        return "✓ Signed in to GitHub as \(login)"
    }

    /// The approve hand-off (W2c) for a scope_missing credential: the permissions GitHub named.
    public static func approveLine(_ credential: DaemonAPI.ProviderCredential) -> String {
        let named = (credential.permissionsMissing ?? []).map(permissionTitle)
        let which = named.isEmpty ? "the Codespaces permissions" : named.formatted(.list(type: .and))
        return "Agent Loops Dev does not have \(which) yet. The owner of the installation approves them once on GitHub."
    }

    /// GitHub's permission name, such as codespaces_lifecycle_admin=write, in words.
    public static func permissionTitle(_ permission: String) -> String {
        let (name, level) = permission.split(separator: "=", maxSplits: 1).map(String.init).pair
        let title = switch name {
        case "codespaces": "Codespaces"
        case "codespaces_lifecycle_admin": "Codespaces lifecycle admin"
        case "codespaces_metadata": "Codespaces metadata"
        default: name.replacingOccurrences(of: "_", with: " ")
        }
        switch level {
        case "write": return "\(title) (read and write)"
        case "read": return "\(title) (read)"
        default: return title
        }
    }

    // MARK: W3 Choose a machine

    public static func connectedAs(_ credential: DaemonAPI.ProviderCredential?) -> String {
        guard let login = credential?.account, !login.isEmpty else { return "✓ Connected to GitHub" }
        return "✓ Connected to GitHub as \(login)"
    }

    public static let lead = "A new codespace for agents"
    public static let repository = "Repository"
    public static let machine = "Machine type"
    public static let name = "Name"
    public static let idle = "Stops after idle"
    public static let moreOptions = "More options (idle timeout)"
    public static let reading = "Reading your repositories and machine types from GitHub…"
    public static let make = "Make Codespace"
    public static let tryAgain = "Try Again"
    public static let reconnect = "Reconnect…"
    public static let notListed = "Do not see a repository? Agent Loops Dev is not installed there."
    public static let githubDefault = "GitHub’s default for the repository"
    public static let defaultMachineLine = "GitHub chooses the machine type that the repository’s policy permits. Its price shows on GitHub."

    /// The repositories the options list (the first page, #9740), in their order.
    public static func repositories(_ field: [String: JSONValue]?) -> [String] {
        field?["enum"]?.arrayValue?.compactMap(\.stringValue) ?? []
    }

    /// The machine types of `repository`, when the options read them: the options read only the
    /// first repository's (#9740), so another repository has GitHub's default (#10613 carries
    /// each repository's).
    public static func machines(for repository: String, repositories: [String], in field: [String: JSONValue]?) -> [String] {
        guard repository == repositories.first else { return [] }
        return field?["enum"]?.arrayValue?.compactMap(\.stringValue) ?? []
    }

    /// Who pays for the first repository's codespaces, as GitHub said it (billable_owner).
    public static func payer(for repository: String, repositories: [String], in field: [String: JSONValue]?) -> String? {
        guard repository == repositories.first else { return nil }
        return field?["x-billableOwner"]?.stringValue
    }

    /// GitHub's no to codespaces/new for the first repository, in its own words (U4, #9738).
    public static func refused(for repository: String, repositories: [String], in field: [String: JSONValue]?) -> String? {
        guard repository == repositories.first, let said = field?["x-refused"]?.stringValue, !said.isEmpty else { return nil }
        return "GitHub: “\(said)”"
    }

    /// A machine type's size (cpus, storage), from the options' x-sizes.
    public static func size(_ machine: String, in field: [String: JSONValue]?) -> (cpus: Int, storageGB: Int)? {
        guard let size = field?["x-sizes"]?.objectValue?[machine]?.objectValue, let cpus = size["cpus"]?.intValue else { return nil }
        let bytes: Double = switch size["storageBytes"] {
        case .int(let n): Double(n)
        case .double(let n): n
        default: 0
        }
        return (cpus, Int((bytes / 1_073_741_824).rounded()))
    }

    /// GitHub's list price for an hour of a machine with `cpus` cores (#7788: GitHub's API gives
    /// no price; 2 cores $0.18 an hour, and the same per core for each size).
    public static func hourly(cpus: Int) -> Double? {
        guard [2, 4, 8, 16, 32].contains(cpus) else { return nil }
        return 0.09 * Double(cpus)
    }

    /// GitHub's list price for storage: $0.07 per GB a month.
    public static let storagePerGBMonth = 0.07

    /// A machine type's line: "2 cores · 8 GB RAM · 32 GB disk · $0.18/hour".
    public static func machineTitle(_ machine: String, in field: [String: JSONValue]?) -> String {
        let title = field?["x-titles"]?.objectValue?[machine]?.stringValue ?? machine
        guard let size = size(machine, in: field), let hourly = hourly(cpus: size.cpus) else { return title }
        return "\(title) · \(dollars(hourly))/hour"
    }

    /// The cost box above Make Codespace (W3): who pays, the hour, the disk, the idle stop.
    public static func costLine(name: String, machine: String, payer: String?, idleMinutes: Int?,
                                in field: [String: JSONValue]?) -> String {
        var parts: [String] = []
        if let payer { parts.append("Paid by \(payer).") }
        let who = payer ?? "GitHub"
        if let size = size(machine, in: field), let hourly = hourly(cpus: size.cpus) {
            let charges = payer == nil ? "GitHub charges" : "GitHub charges \(who)"
            var line = "\(charges) about \(dollars(hourly)) an hour while \(name) runs"
            if size.storageGB > 0 {
                let disk = Double(size.storageGB) * storagePerGBMonth
                line += ", and about \(dollars(disk)) a month for its \(size.storageGB) GB disk until you delete it."
            } else {
                line += ", and for its disk until you delete it."
            }
            parts.append(line)
        } else {
            parts.append("GitHub charges for the codespace while it runs, and for its disk until you delete it.")
        }
        if payer == nil || payer?.isEmpty == true {
            parts.append("GitHub uses your plan’s free core hours first.")
        }
        if let idleMinutes { parts.append("It stops after \(idleMinutes) min with no agent work.") }
        return parts.joined(separator: " ")
    }

    /// "$0.18", "$2.24"
    public static func dollars(_ amount: Double) -> String {
        amount.formatted(.currency(code: "USD").precision(.fractionLength(2)).locale(Locale(identifier: "en_US")))
    }

    /// The idle timeouts the options offer, in minutes, the first being the default.
    public static func idleChoices(_ field: [String: JSONValue]?) -> [Int] {
        field?["enum"]?.arrayValue?.compactMap(\.intValue) ?? []
    }

    /// "4 h", "30 min"
    public static func idleTitle(_ minutes: Int) -> String {
        minutes >= 60 && minutes % 60 == 0 ? "\(minutes / 60) h" : "\(minutes) min"
    }

    /// The next free name: agents-1, agents-2, … past the provider's codespaces.
    public static func nextName(_ taken: [String]) -> String {
        let names = Set(taken)
        var n = 1
        while names.contains("agents-\(n)") { n += 1 }
        return "agents-\(n)"
    }

    /// A display name as GitHub takes it: 1 to 48 characters, no new line.
    public static func displayName(_ typed: String) -> String? {
        let name = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard (1...48).contains(name.count), !name.contains(where: \.isNewline) else { return nil }
        return name
    }

    /// The options of a make (providers/create): the repository, the machine when one is
    /// chosen (none is GitHub's default), and the idle timeout.
    public static func values(repository: String, machine: String, idleMinutes: Int?) -> [String: JSONValue] {
        var values: [String: JSONValue] = ["repository": .string(repository)]
        if !machine.isEmpty { values["machine"] = .string(machine) }
        if let idleMinutes { values["idleTimeout"] = .int(idleMinutes) }
        return values
    }

    /// Whether the options' failure is the App's missing installation (#9740's words).
    public static func isNotInstalled(_ words: String) -> Bool {
        words.contains("not installed")
    }

    // MARK: W4 Set up

    public static let starting = "Asking GitHub…"
    public static func ready(_ name: String) -> String { "\(name) is ready." }
    public static let readyLine = "Agents can work on it now. It stops when it is idle, and starts again when a session needs it."
    public static let closeNote = "You can close this. The machine shows in Machines when it joins."
    public static func failedNote(_ name: String) -> String {
        "Re-run sets up \(name) again on the same codespace. Delete it on GitHub to stop paying for it."
    }
    public static let rerun = "Re-run"
    public static let done = "Done"
    public static let close = "Close"
    public static let showMachine = "Show Machine"
    public static let addAnother = "Add Another Codespace"
    public static let openGitHub = "Open Codespaces on GitHub"

    // MARK: W6 The card

    public static let connectedChip = "Connected"
    public static let disconnected = "GitHub disconnected Dragon Rider. Reconnect to start and stop its codespaces."

    /// A guided Codespaces provider: a codespaces-api one with a credential (the device flow's).
    public static func isGuided(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        provider.preset == preset && provider.credential != nil
    }

    public static func chip(_ credential: DaemonAPI.ProviderCredential, machineOffline: Bool) -> String {
        credential.chip(machineOffline: machineOffline)
    }

    /// "alexec · Agent Loops Dev"
    public static func accountLine(_ credential: DaemonAPI.ProviderCredential) -> String {
        guard let login = credential.account, !login.isEmpty else { return "Agent Loops Dev" }
        return "\(login) · Agent Loops Dev"
    }

    /// What a state that needs the person says on the card, or nil when it is connected.
    public static func note(_ credential: DaemonAPI.ProviderCredential, machine: String?, machineOffline: Bool) -> String? {
        if machineOffline {
            return "\(machine ?? "The machine") keeps the GitHub connection and is offline. Codespaces cannot start or stop until it is back."
        }
        switch credential.state {
        case "disconnected": return disconnected
        case "not_installed": return "Agent Loops Dev is not installed on your account yet. Install it on GitHub; the card checks again by itself."
        case "scope_missing": return approveLine(credential)
        default: return nil
        }
    }

    /// Remove's note: a public client cannot revoke the grant (gate 1), so it says where to.
    public static func removeNote(machine: String?) -> String {
        "Dragon Rider forgets the GitHub token on \(machine ?? "its machine"); it ends by itself in 8 hours. Its codespaces stay: delete them on GitHub to stop paying for them. To end the grant now, revoke Agent Loops Dev under GitHub Settings ▸ Applications."
    }
}

private extension Array where Element == String {
    /// The first two items, with "" for a missing one.
    var pair: (String, String) { (first ?? "", count > 1 ? self[1] : "") }
}
