import Foundation

/// The guided Google Compute Engine set-up (#7800; specs/7796-gce-guided-setup W-G1–W-G4): the
/// words of the Mac's Connect, Choose a project and a machine, and Set up steps, and of the
/// provider's card, with the small choices behind them. The web port (#7803) says the same.
/// The Mac offers it when the control plane has providers.google/3.
public enum GoogleSetupWords {
    public static let preset = "gcp-compute-api"
    public static let steps = ["Connect", "Choose a machine", "Set up"]
    public static let defaultZone = "us-central1-a"
    public static let defaultUser = "agents"

    /// The secrets the carrier keeps for each way (spec §3.2).
    public static let keySecret = "GOOGLE_SERVICE_ACCOUNT_KEY"
    public static let configSecret = "GOOGLE_CREDENTIAL_CONFIG"

    // W1: its row in Add a Provider.
    public static let rowSummary = "Make VMs in your Google Cloud project, with the progress of each set-up."

    // MARK: W-G1 Connect

    /// The ways to connect, in the order to offer them (spec §2).
    public enum Way: String, CaseIterable, Sendable {
        case attached
        case oauth
        case federation
        case serviceAccountKey

        public var title: String {
            switch self {
            case .attached: "Use This Machine’s Identity"
            case .oauth: "Connect Google…"
            case .federation: "Credential configuration file"
            case .serviceAccountKey: "Service account key"
            }
        }
    }

    public static let intro = "Dragon Rider makes VMs in your Google Cloud project, and starts and stops them. It turns on no API and changes no role or firewall."
    public static let keeps = "Keeps the connection"
    public static let keepsHelp = "This machine keeps the Google credential and calls Compute Engine. The control plane keeps none."
    public static let noMachine = "Add a machine first. One of your machines keeps the Google connection and calls Compute Engine."
    public static let project = "Project"
    public static let projectPrompt = "my-agents-project"
    public static let projectHelp = "The ID of the Google Cloud project for the VMs. You can choose another in the next step."
    public static let zone = "Zone"
    public static let zoneHelp = "The zone for new VMs. You can choose another for each VM."
    public static let anotherWay = "Use another way (credential file, service account key)"
    public static let oauthLine = "Your browser opens Google: choose the account and Allow. Dragon Rider asks for Compute Engine and the list of your projects only."
    public static let unverified = "Google shows a warning because Dragon Rider is not verified yet. A service account key works with no warning."
    public static let keyLine = "A service account’s JSON key. The machine that keeps the connection keeps it; this window forgets it."
    public static let keyRole = "The service account needs Compute Instance Admin (v1) on the project."
    public static let configLine = "An external_account file from workload identity federation. It holds no secret; the machine that keeps the connection keeps it."
    public static let chooseKey = "Choose Key File…"
    public static let chooseConfig = "Choose File…"
    public static let connect = "Connect"
    public static let none = "None"
    public static let notKey = "That file is not a service account’s JSON key."
    public static let notConfig = "That file is not a credential configuration file (an external_account JSON file)."
    public static let useIt = "Use It"
    public static let waiting = "Waiting for Google…"
    public static let waitingHelp = "Finish in your browser. Close this sheet to stop."
    public static let openAgain = "Open the Page Again"

    public static func attachedLine(_ method: DaemonAPI.ProviderConnectMethod, machine: String?) -> String {
        let who = method.account.map { " (\($0))" } ?? ""
        return "\(machine ?? "This machine") is a Compute Engine VM: it uses its own service account\(who), with no key."
    }

    /// The ways a carrier offers, in order: attached first when the carrier found it.
    public static func ways(_ found: DaemonAPI.ProviderDiscovered?) -> [Way] {
        var ways: [Way] = []
        if found?.method(Way.attached.rawValue) != nil { ways.append(.attached) }
        ways += [.oauth, .federation, .serviceAccountKey]
        return ways
    }

    /// The way to choose first: the attached identity when it works, else Google sign-in.
    public static func firstWay(_ found: DaemonAPI.ProviderDiscovered?) -> Way {
        found?.method(Way.attached.rawValue)?.available == true ? .attached : .oauth
    }

    /// A project ID as Google takes it: 6 to 30 lower-case letters, digits and dashes, from a letter.
    public static func projectID(_ typed: String) -> String? {
        let id = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard (6...30).contains(id.count), let first = id.first, first.isASCII, first.isLowercase,
              id.allSatisfy({ $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "-") }), id.last != "-" else { return nil }
        return id
    }

    /// A zone's name: lower-case letters, digits and dashes.
    public static func zoneName(_ typed: String) -> String? {
        let zone = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !zone.isEmpty, zone.allSatisfy({ $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "-") }) else { return nil }
        return zone
    }

    /// A service account key's email and project, or nil when the JSON is not a key.
    public static func keyFile(_ data: Data) -> (account: String, project: String?)? {
        guard let object = (try? JSONValue.parse(data))?.objectValue, object["type"]?.stringValue == "service_account",
              let email = object["client_email"]?.stringValue, object["private_key"]?.stringValue != nil else { return nil }
        return (email, object["project_id"]?.stringValue)
    }

    /// A credential configuration file's audience (its pool and provider), or nil when the JSON
    /// is not an external_account file.
    public static func configFile(_ data: Data) -> String? {
        guard let object = (try? JSONValue.parse(data))?.objectValue, object["type"]?.stringValue == "external_account" else {
            return nil
        }
        let audience = object["audience"]?.stringValue ?? ""
        if let pool = audience.range(of: "workloadIdentityPools/") {
            return String(audience[pool.upperBound...])
        }
        return audience.isEmpty ? "external_account" : audience
    }

    /// The new provider's commands (spec §3.1): its project, zone and way. Its label is the
    /// control plane's default, agents-<id>, or the one it had.
    public static func commands(project: String, zone: String, way: Way) -> JSONValue {
        var commands: [String: JSONValue] = ["preset": .string(preset), "project": .string(project), "zone": .string(zone),
                                             "user": .string(defaultUser)]
        commands["credential"] = .string(way.rawValue)
        return .object(commands)
    }

    /// The provider's name.
    public static func providerName(project: String) -> String { "Google Cloud \(project)" }

    /// What a refused Connect says, and whether the provider exists already (spec §6).
    public static func refusal(reason: String?, words: String) -> String {
        switch reason {
        case "denied": "Google did not connect: you chose Cancel or Deny."
        case "expired": "That sign-in took too long, or was started somewhere else. Connect again."
        case "scope_missing": "Google gave Dragon Rider less than it needs. Connect again, and keep each permission it asks for."
        case "disconnected": disconnected
        default: words
        }
    }

    // MARK: W-G2 Choose a project and a machine

    public static func connectedAs(_ credential: DaemonAPI.ProviderCredential?) -> String {
        guard let credential else { return "✓ Connected" }
        let how = switch credential.method {
        case "attached": " with the machine’s identity"
        case "federation": " with workload identity federation"
        case "serviceAccountKey": " with a service account key"
        default: ""
        }
        return "✓ Connected as \(credential.account ?? "your Google account")\(how)"
    }

    public static let projectPicker = "Project"
    public static let typeProject = "Type a project ID"
    public static let morePast200 = "Google has more than 200 projects for this account. Type the project’s ID."
    public static let noProjects = "Google lists no project for this connection. Type the project’s ID."
    public static let changeProject = "Use This Project"
    public static let checking = "Checking the project…"
    public static let machine = "Machine"
    public static let name = "Name"
    public static let moreOptions = "More options (image, disk size)"
    public static let image = "Image"
    public static let disk = "Disk (GB)"
    public static let make = "Make VM"
    public static let tryAgain = "Try Again"
    public static let checkAgain = "Check Again"
    public static let copyForAdmin = "Copy Message for Admin"
    public static let reconnect = "Reconnect…"
    public static let createUnproven = "Making a VM is checked when you make the first one."

    /// A project's line in the picker: "My project (my-project)".
    public static func projectTitle(_ project: DaemonAPI.ProviderGoogleProject) -> String {
        guard let name = project.name, !name.isEmpty, name != project.id else { return project.id }
        return "\(name) (\(project.id))"
    }

    /// The check's ticks when the project can be used (W-G2).
    public static func checkLine(_ check: DaemonAPI.ProviderGoogleCheck) -> String {
        var parts: [String] = []
        if check.computeOn != false { parts.append("✓ Compute Engine is on") }
        if check.canList != false { parts.append(check.createProven ? "✓ you can make VMs" : "✓ you can list VMs") }
        return parts.joined(separator: " · ")
    }

    /// The check can make a VM: connected, or a state the person may try anyway.
    public static func usable(_ check: DaemonAPI.ProviderGoogleCheck?) -> Bool { check?.state == "connected" }

    /// What a check that needs someone says (W-G3), with Google's own reason when it gave one.
    public static func problem(_ check: DaemonAPI.ProviderGoogleCheck) -> String {
        let said = check.reason.map { " \($0)" } ?? ""
        switch check.state {
        case "api_disabled": return "Compute Engine is not turned on in “\(check.project)”."
        case "permission_denied":
            let missing = check.permission.map { " Google says it needs \($0)." } ?? ""
            return "You can see “\(check.project)” but cannot make VMs. Ask an admin for the role “Compute Instance Admin (v1)”.\(missing)"
        case "billing_disabled": return "“\(check.project)” has no billing account."
        case "not_found": return "Google finds no project “\(check.project)” for this connection."
        case "scope_missing": return "This connection cannot use Compute Engine. Reconnect, and keep each permission Google asks for.\(said)"
        case "disconnected": return disconnected
        default: return check.reason ?? "Google refused “\(check.project)”."
        }
    }

    /// The button to the console page for a check's action.
    public static func pageButton(_ check: DaemonAPI.ProviderGoogleCheck) -> String {
        switch check.state {
        case "api_disabled": "Turn It On in Google Cloud"
        case "billing_disabled": "Open Billing"
        case "permission_denied": "Open IAM"
        default: "Open Google Cloud"
        }
    }

    /// Reconnect fixes it; Check Again does not.
    public static func needsReconnect(_ state: String?) -> Bool { state == "disconnected" || state == "scope_missing" }

    /// Copy Message for Admin (spec §7): plain text that names the project, the roles and the API.
    public static func adminMessage(_ check: DaemonAPI.ProviderGoogleCheck, account: String?) -> String {
        if let message = check.message, !message.isEmpty { return message }
        let who = account ?? "My account"
        switch check.state {
        case "api_disabled":
            return "Please turn on the Compute Engine API in the Google Cloud project \(check.project): https://console.cloud.google.com/apis/library/compute.googleapis.com?project=\(check.project)"
        case "billing_disabled":
            return "Please link a billing account to the Google Cloud project \(check.project), so that \(who) can make Compute Engine VMs."
        default:
            let permission = check.permission.map { " (Google says it needs \($0))" } ?? ""
            return "Please give \(who) the role Compute Instance Admin (v1) on the Google Cloud project \(check.project)\(permission), so that it can make Compute Engine VMs for agents."
        }
    }

    /// A zone's title from the options, else its name.
    public static func title(_ value: String, in field: [String: JSONValue]?) -> String {
        field?["x-titles"]?.objectValue?[value]?.stringValue ?? value
    }

    /// A machine type's line: its title and "about $N/month" when the build's table has it.
    public static func machineTitle(_ value: String, in field: [String: JSONValue]?) -> String {
        let title = title(value, in: field)
        guard let cost = field?["x-costs"]?.objectValue?[value]?.stringValue else { return title }
        return "\(title) · \(cost)"
    }

    /// A machine type is in the zone, by the options' x-sizes; true when they do not say.
    public static func offered(_ type: String, zone: String, in field: [String: JSONValue]?) -> Bool {
        guard let zones = field?["x-sizes"]?.objectValue?[type]?.objectValue?["zones"]?.arrayValue else { return true }
        return zones.contains { $0.stringValue == zone }
    }

    /// The cost line under the form (W-G2): what Google charges while the VM runs and while its
    /// disk exists, and that Google bills the exact amount.
    public static func costLine(_ type: String, in field: [String: JSONValue]?) -> String {
        let dated = field?["x-prices"]?.stringValue.map { " \($0)" } ?? ""
        guard let cost = field?["x-costs"]?.objectValue?[type]?.stringValue else {
            return "Google charges for the VM while it runs, and for its disk while it exists. Delete it to stop. The build has no price for \(type): Google bills the exact amount."
        }
        return "Google charges \(cost) while the VM runs, and for its disk while it exists. Delete it to stop. Google bills the exact amount.\(dated)"
    }

    /// The next free name: agents-1, agents-2, … past the provider's VMs.
    public static func nextName(_ taken: [String]) -> String {
        let names = Set(taken)
        var n = 1
        while names.contains("agents-\(n)") { n += 1 }
        return "agents-\(n)"
    }

    /// A VM name as Compute Engine takes it: from a letter, lower-case letters, digits and dashes, at most 63.
    public static func vmName(_ typed: String) -> String? {
        let name = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard (1...63).contains(name.count), let first = name.first, first.isASCII, first.isLowercase, name.last != "-",
              name.allSatisfy({ $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "-") }) else { return nil }
        return name
    }

    // MARK: W-G4 Set up

    public static let starting = "Asking Google…"
    public static func ready(_ name: String) -> String { "\(name) is ready for agents." }
    public static let readyLine = "It is in Machines. Agents can work on it now."
    public static let closeNote = "You can close this sheet: the set-up goes on, and the provider’s card shows it."
    public static func failedNote(_ name: String) -> String {
        "Re-run sets up \(name) again on the same VM. Delete it in Google Cloud to stop paying for it."
    }
    public static let rerun = "Re-run"
    public static let done = "Done"
    public static let close = "Close"
    public static let showMachine = "Show Machine"
    public static let addAnother = "Make Another VM"
    public static let copy = "Copy"
    public static let openVM = "Open in Google Cloud"

    /// The VM's page in the Google Cloud console.
    public static func vmPage(project: String, zone: String, name: String) -> URL? {
        URL(string: "https://console.cloud.google.com/compute/instancesDetail/zones/\(zone)/instances/\(name)?project=\(project)")
    }

    /// The firewall command a closed port 22 gives (spec §4), out of a set-up step's line.
    public static func firewallCommand(_ line: String) -> String? {
        guard let start = line.range(of: "gcloud compute firewall-rules create") else { return nil }
        let command = line[start.lowerBound...].prefix { $0 != "\n" && $0 != "`" }
        return String(command).trimmingCharacters(in: CharacterSet(charactersIn: " ."))
    }

    // MARK: W6 The card

    public static let connectedChip = "Connected"
    public static let disconnected = "Google stopped the connection. Reconnect to start and stop its VMs."

    /// A guided Google provider: a gcp-compute-api one with a credential.
    public static func isGuided(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        provider.preset == preset && provider.credential != nil
    }

    public static func chip(_ credential: DaemonAPI.ProviderCredential, machineOffline: Bool) -> String {
        if machineOffline { return "Offline" }
        switch credential.state {
        case "connected": return connectedChip
        case "disconnected": return "Disconnected"
        default: return "Needs you"
        }
    }

    /// "alex@example.com · service account key"
    public static func accountLine(_ credential: DaemonAPI.ProviderCredential) -> String {
        let how = switch credential.method {
        case "oauth": "Google sign-in"
        case "attached": "the machine’s identity"
        case "federation": "workload identity federation"
        default: "service account key"
        }
        guard let account = credential.account, !account.isEmpty else { return how }
        return "\(account) · \(how)"
    }

    /// What a state that needs the person says on the card, or nil when it is connected.
    public static func note(_ credential: DaemonAPI.ProviderCredential, machine: String?, machineOffline: Bool) -> String? {
        if machineOffline {
            return "\(machine ?? "The machine") keeps the Google connection and is offline. VMs cannot start or stop until it is back."
        }
        switch credential.state {
        case "disconnected": return disconnected
        case "scope_missing": return "This connection cannot use Compute Engine. Reconnect, and keep each permission Google asks for."
        case "api_disabled": return "Compute Engine is not turned on in the project. Turn it on, then New Machine… checks again."
        case "permission_denied": return "Google refused a call: the account needs Compute Instance Admin (v1) on the project."
        case "billing_disabled": return "The project has no billing account, so Google makes no VM."
        default: return nil
        }
    }

    /// Remove's note: the grant is revoked for a sign-in; the VMs stay.
    public static func removeNote(_ credential: DaemonAPI.ProviderCredential, machine: String?) -> String {
        let forget = "Dragon Rider forgets the connection on \(machine ?? "its machine"). Its VMs stay: delete them in Google Cloud to stop paying for them."
        guard credential.method == "oauth" else { return forget }
        return forget + " The Google sign-in is revoked; if that fails, remove Dragon Rider under Google Account ▸ Security ▸ Third-party access."
    }
}
