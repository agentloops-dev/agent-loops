import AgentsKitCore
import SwiftUI

/// Settings ▸ Machine Providers (#691, layouts.md L3): each machine provider as a card of its
/// settings and its provider-level controls. Its machines are not listed here (#7785): the
/// sidebar's Machines has them, with Join, Delete, Retry, Link to Provider… and Stop when idle.
/// A machine of the person's carries each provider: it runs its server and keeps its secrets
/// (#3398, #3496).
struct ControlProvidersPage: View {
    let control: ControlSettingsModel
    @State private var adding = false
    @State private var removing: DaemonAPI.ProviderSummary?
    /// New Machine… (US5, L9; was New Machine…).
    @State private var making: DaemonAPI.ProviderSummary?
    /// Edit… (#1932): a preset's name, and its token or keys again.
    @State private var editing: DaemonAPI.ProviderSummary?
    /// Reconnect… on an OAuth provider's card (#6074, W6).
    @State private var reconnecting: DaemonAPI.ProviderSummary?
    /// A machine group's page, open in place of the providers (#7972).
    @State private var openGroup: String?
    /// The guided Coder set-up (#7801), at Connect (Reconnect…) or Choose a machine (New Machine…).
    @State private var coderSetup: CoderSetupAsk?

    struct CoderSetupAsk: Identifiable {
        let id = UUID()
        let start: CoderSetupSheet.Start
    }

    /// The guided AWS EC2 set-up (#7802), at Connect (Reconnect…, Use a Role…) or Choose a machine.
    @State private var awsSetup: AWSSetupAsk?

    struct AWSSetupAsk: Identifiable {
        let id = UUID()
        let start: AWSSetupSheet.Start
    }

    private func guidedAWS(_ provider: DaemonAPI.ProviderSummary) -> Bool { AWSSetupWords.isGuided(provider) }

    /// The guided Google Compute Engine set-up (#7800), at Connect (Reconnect…) or Choose a machine.
    @State private var googleSetup: GoogleSetupAsk?

    struct GoogleSetupAsk: Identifiable {
        let id = UUID()
        let start: GoogleSetupSheet.Start
    }

    /// A guided Google provider, on a control plane that reads its projects and check.
    private func guidedGoogle(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        control.supportsGuidedGoogle && GoogleSetupWords.isGuided(provider)
    }

    /// The guided GitHub Codespaces set-up (#7789), at Connect (Reconnect…) or Choose a machine.
    @State private var codespacesSetup: CodespacesSetupAsk?

    struct CodespacesSetupAsk: Identifiable {
        let id = UUID()
        let start: CodespacesSetupSheet.Start
    }

    /// A guided Codespaces provider, on a control plane that connects it with the device flow.
    private func guidedCodespaces(_ provider: DaemonAPI.ProviderSummary) -> Bool {
        control.supportsGuidedCodespaces && CodespacesSetupWords.isGuided(provider)
    }

    private func guided(_ provider: DaemonAPI.ProviderSummary) -> Bool { CoderSetupWords.isGuided(provider) }
    /// Whether this page draws machine groups: the control plane has them.
    private var showsGroups: Bool { control.machineGroups.here }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if showsGroups, let openGroup {
                MachineGroupPage(control: control, id: openGroup) { self.openGroup = nil }
            } else if let off = control.providersOff {
                Text(off)
                    .appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                ForEach(control.providers) { provider in
                    providerCard(provider)
                }
                // Only an admin adds one (#1761).
                if control.isAdmin {
                    Button("Add Provider…") { adding = true }.buttonStyle(.paper)
                }
                Text("A provider starts and stops your machines: Docker containers, DigitalOcean Droplets, GitHub Codespaces, Coder workspaces, Google Cloud Workstations and Compute Engine VMs, AWS EC2 instances, or anything with a command. One of your machines carries it: it runs there and keeps its tokens, and the control plane keeps none.")
                    .appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        // Lists every provider again when the page opens (FR-004).
        .task { await control.listMachinesAgain() }
        // The machine groups from the control plane's records (#7972), never a live call.
        .task(id: showsGroups) { if showsGroups { await control.machineGroups.load() } }
        .sheet(isPresented: $adding) { AddProviderSheet(control: control).paperSheet() }
        .sheet(item: $editing) { provider in EditProviderSheet(control: control, provider: provider).paperSheet() }
        .sheet(item: $reconnecting) { provider in
            DigitalOceanConnect(control: control, reconnecting: provider, cancel: { reconnecting = nil }) { _ in reconnecting = nil }
                .paperSheet()
        }
        .sheet(item: $coderSetup) { ask in
            CoderSetupSheet(control: control, step: ask.start, close: { coderSetup = nil }).paperSheet()
        }
        .sheet(item: $awsSetup) { ask in
            AWSSetupSheet(control: control, step: ask.start, close: { awsSetup = nil }).paperSheet()
        }
        .sheet(item: $googleSetup) { ask in
            GoogleSetupSheet(control: control, step: ask.start, close: { googleSetup = nil }).paperSheet()
        }
        .sheet(item: $codespacesSetup) { ask in
            CodespacesSetupSheet(control: control, step: ask.start, close: { codespacesSetup = nil }).paperSheet()
        }
        // The same form as Machines ▸ New Machine…, at this provider.
        .sheet(item: $making) { provider in
            AddMachineSheet(control: control, start: .provider(provider.id)).paperSheet()
        }
        .heldAlert(removing.map { "Remove \($0.name)?" } ?? "",
                   isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                   presenting: removing) { provider in
            Button("Remove", role: .destructive) { Task { await control.removeProvider(provider.id) } }
            Button("Cancel", role: .cancel) {}
        } message: { provider in
            if let coder = provider.coder, guided(provider) {
                Text(CoderSetupWords.removeNote(coder, machine: provider.machineName))
            } else if let aws = provider.aws, guidedAWS(provider) {
                Text(AWSSetupWords.removeNote(aws, machine: provider.machineName))
            } else if let credential = provider.credential, guidedGoogle(provider) {
                Text(GoogleSetupWords.removeNote(credential, machine: provider.machineName))
            } else if guidedCodespaces(provider) {
                Text(CodespacesSetupWords.removeNote(machine: provider.machineName))
            } else {
                Text(DigitalOceanConnectWords.isOAuth(provider) ? DigitalOceanConnectWords.removeNote
                     : "Its machines stay as they are, unlinked: nothing here can start or stop them any more.")
            }
        }
    }

    private func providerCard(_ provider: DaemonAPI.ProviderSummary) -> some View {
        ControlCard {
            ControlRow(dot: .none, title: provider.name, chip: kindChip(provider), detail: providerLine(provider)) {
                HStack(spacing: 8) {
                if guided(provider) {
                    // W6 (#7801): New Machine… opens Choose a machine; Reconnect… opens Connect.
                    Button("New Machine…") { coderSetup = CoderSetupAsk(start: .choose(provider.id)) }.buttonStyle(.paper)
                        .disabled(!provider.usable)
                    if control.isAdmin {
                        Button(CoderSetupWords.reconnect) { coderSetup = CoderSetupAsk(start: .connect(reconnecting: provider)) }
                            .buttonStyle(.paper)
                    }
                } else if guidedAWS(provider) {
                    // W6 (#7802): New Machine… opens Choose a machine; Reconnect… opens Connect.
                    Button("New Machine…") { awsSetup = AWSSetupAsk(start: .choose(provider.id)) }.buttonStyle(.paper)
                        .disabled(!provider.usable)
                    if control.isAdmin {
                        Button(AWSSetupWords.reconnect) { awsSetup = AWSSetupAsk(start: .connect(reconnecting: provider)) }
                            .buttonStyle(.paper)
                    }
                } else if guidedGoogle(provider) {
                    // W-G2 (#7800): New Machine… opens Choose a machine; Reconnect… opens Connect.
                    Button("New Machine…") { googleSetup = GoogleSetupAsk(start: .choose(provider.id)) }.buttonStyle(.paper)
                        .disabled(!provider.usable)
                    if control.isAdmin {
                        Button(GoogleSetupWords.reconnect) { googleSetup = GoogleSetupAsk(start: .connect(reconnecting: provider)) }
                            .buttonStyle(.paper)
                    }
                } else if guidedCodespaces(provider) {
                    // W6 (#7789): New Machine… opens Choose a machine; Reconnect… opens Connect.
                    Button("New Machine…") { codespacesSetup = CodespacesSetupAsk(start: .choose(provider.id)) }.buttonStyle(.paper)
                        .disabled(!provider.usable)
                    if control.isAdmin {
                        Button(CodespacesSetupWords.reconnect) {
                            codespacesSetup = CodespacesSetupAsk(start: .connect(reconnecting: provider))
                        }
                        .buttonStyle(.paper)
                    }
                } else if provider.capabilities.contains("create") {
                    Button("New Machine…") { making = provider }.buttonStyle(.paper)
                        .disabled(!provider.usable)
                        .help(provider.usable ? "" : GroupWords.mayNotUse(provider, groups: control.groups))
                }
                // W6 (#6074): connect again with the browser, on the machine that keeps it.
                if control.isAdmin, DigitalOceanConnectWords.isOAuth(provider) {
                    Button(DigitalOceanConnectWords.reconnect) { reconnecting = provider }.buttonStyle(.paper)
                }
                // W2c (#7802): a manual aws-ec2-api provider converts in place, its links kept.
                if control.isAdmin, control.supportsGuidedAWS, AWSSetupWords.isManual(provider) {
                    Button(AWSSetupWords.useRole) { awsSetup = AWSSetupAsk(start: .connect(reconnecting: provider)) }
                        .buttonStyle(.paper)
                        .help(AWSSetupWords.useRoleNote)
                }
                Menu {
                    // Who may start machines from it (#1761): an admin gives it to a group.
                    if control.isAdmin {
                        ProviderGroupPicker(provider: provider, groups: control.groups) { group in
                            Task { await control.setGroup(provider.id, group) }
                        }
                        .pickerStyle(.menu)
                        Divider()
                    }
                    // A preset's name, and an API one's token or keys, as on the web page (#1932).
                    if control.isAdmin, provider.preset != nil {
                        Button("Edit…") { editing = provider }
                    }
                    // The provider New Machine uses (#3979).
                    if provider.capabilities.contains("create"), provider.usable, provider.default != true {
                        Button("Make Default") { Task { await control.makeDefault(provider.id) } }
                    }
                    Button("List Again") { Task { await control.listMachinesAgain(provider.id) } }
                    if control.isAdmin {
                        Divider()
                        Button("Remove…") { removing = provider }
                    }
                } label: {
                    Image(icon: "ellipsis.circle")
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .accessibilityLabel("More for \(provider.name)")
                }
                .fixedSize()
            }
            // A provider with the groups tools lists its autoscale pools (#7972).
            if showsGroups, provider.capabilities.contains("groups") {
                MachineGroupRows(control: control, provider: provider) { openGroup = $0 }
            }
        }
    }

    /// Its kind, after "default" on the one New Machine uses (#3979).
    private func kindChip(_ provider: DaemonAPI.ProviderSummary) -> String {
        // W6 (#7801): a guided Coder connection says its state.
        if let coder = provider.coder, guided(provider) {
            let words = CoderSetupWords.chip(coder, machineOffline: provider.machineOffline == true)
            return provider.default == true ? "default · " + words : words
        }
        if let aws = provider.aws, guidedAWS(provider) {
            let words = AWSSetupWords.chip(aws, machineOffline: provider.machineOffline == true)
            return provider.default == true ? "default · " + words : words
        }
        if let credential = provider.credential, guidedGoogle(provider) {
            let words = GoogleSetupWords.chip(credential, machineOffline: provider.machineOffline == true)
            return provider.default == true ? "default · " + words : words
        }
        if let credential = provider.credential, guidedCodespaces(provider) {
            let words = CodespacesSetupWords.chip(credential, machineOffline: provider.machineOffline == true)
            return provider.default == true ? "default · " + words : words
        }
        // W6 (#6074): an OAuth connection says whether it still works.
        if let oauth = provider.oauth, DigitalOceanConnectWords.isOAuth(provider) {
            let words = oauth.disconnected ? DigitalOceanConnectWords.disconnectedChip : DigitalOceanConnectWords.connectedChip
            return provider.default == true ? "default · " + words : words
        }
        return provider.default == true ? "default · " + kindWords(provider) : kindWords(provider)
    }

    private func kindWords(_ provider: DaemonAPI.ProviderSummary) -> String {
        // An API preset needs only a token; a CLI one, its CLI signed in (#1119).
        if let preset = provider.preset {
            return "command provider · \(preset) · \(AddProviderSheet.Kind.byAPI(preset) ? "API" : "CLI")"
        }
        return "command provider"
    }

    private func providerLine(_ provider: DaemonAPI.ProviderSummary) -> String {
        var parts: [String] = []
        var noted = false
        // W6 (#7801): the deployment, the account, how it signed in and when its key ends; then
        // what a state that needs the person asks for.
        if let coder = provider.coder, guided(provider) {
            if let note = CoderSetupWords.note(coder, machine: provider.machineName, machineOffline: provider.machineOffline == true) {
                parts.append(note)
                noted = true
            }
            parts.append(CoderSetupWords.accountLine(coder))
        }
        // W6 (#7802): the account, region, tag and role; then what a state that needs the person asks for.
        if let aws = provider.aws, guidedAWS(provider) {
            if let note = AWSSetupWords.note(aws, machine: provider.machineName, machineOffline: provider.machineOffline == true) {
                parts.append(note)
                noted = true
            }
            parts.append(AWSSetupWords.accountLine(aws))
            // A set-up in progress shows here after Close (W6).
            let making = provider.workspaces.filter { $0.setupId != nil && $0.joining == true }.count
            if making > 0 { parts.append(making == 1 ? "1 instance setting up" : "\(making) instances setting up") }
        }
        // W6 (#7800): the account and the way; then what a state that needs the person asks for.
        if let credential = provider.credential, guidedGoogle(provider) {
            if let note = GoogleSetupWords.note(credential, machine: provider.machineName, machineOffline: provider.machineOffline == true) {
                parts.append(note)
                noted = true
            }
            parts.append(GoogleSetupWords.accountLine(credential))
            let making = provider.workspaces.filter { $0.joining == true }.count
            if making > 0 { parts.append(making == 1 ? "1 VM setting up" : "\(making) VMs setting up") }
        }
        // W6 (#7789): the GitHub login; then what a state that needs the person asks for.
        if let credential = provider.credential, guidedCodespaces(provider) {
            if let note = CodespacesSetupWords.note(credential, machine: provider.machineName,
                                                    machineOffline: provider.machineOffline == true) {
                parts.append(note)
                noted = true
            }
            parts.append(CodespacesSetupWords.accountLine(credential))
            let making = provider.workspaces.filter { $0.joining == true }.count
            if making > 0 { parts.append(making == 1 ? "1 codespace setting up" : "\(making) codespaces setting up") }
        }
        if let oauth = provider.oauth, DigitalOceanConnectWords.isOAuth(provider) {
            if oauth.disconnected { parts.append(DigitalOceanConnectWords.disconnected) }
            if let account = DigitalOceanConnectWords.accountLine(oauth) { parts.append(account) }
        }
        if let problem = provider.problem, !provider.current || provider.listedAt == nil, provider.oauth?.disconnected != true, !noted {
            parts.append("Could not list: \(problem)")
        }
        if let at = provider.listedAt {
            parts.append("\(provider.current ? "Listed" : "Showing what it listed at") \(at.formatted(date: .omitted, time: .shortened))")
        }
        // How many it lists; the sidebar's Machines has them (#7785).
        if provider.listedAt != nil { parts.append(MachineProviderWords.machineCount(provider.workspaces.count)) }
        if let group = GroupWords.providerLine(provider, groups: control.groups) { parts.append(group) }
        if let tool = provider.sshToolMissing { parts.append("needs \(tool) for ssh") }
        // The machine that carries it (#3496), and when it is offline.
        if let offline = ProviderCarrier.offline(provider) {
            parts.append(offline)
        } else if let carried = ProviderCarrier.carriedBy(provider) {
            parts.append(carried)
        } else if control.isAdmin, provider.preset != nil {
            parts.append(ProviderCarrier.notCarried)
        }
        // Commands written for it that give no ssh (#975); a preset's own way in is its own.
        if provider.preset == nil, !provider.workspaces.isEmpty, provider.workspaces.allSatisfy({ $0.ssh == nil }) {
            parts.append("⚠ No ssh destination: these machines cannot join from Machines, and starting agentsd over ssh will not work for them. Add one by hand: `user@{field}`.")
        }
        return parts.joined(separator: " · ")
    }

}

/// Add a Provider (#691, layouts.md L4, as Alex chose it): pick what kind first, then a short
/// form for just that kind, and the machine that carries it (#3496). A preset needs its CLI
/// signed in there. The MCP server kind and Write It for Me were removed (#6623).
struct AddProviderSheet: View {
    @Environment(\.dismiss) private var dismiss
    let control: ControlSettingsModel
    /// Inside Add a Machine (#2131): the provider added, to go on with, in place of closing.
    var onAdded: ((ProviderID?) -> Void)?

    enum Kind: String, CaseIterable, Identifiable {
        case docker, digitalOcean, codespaces, coder, workstations, compute, aws, commands
        var id: String { rawValue }

        var title: String {
            switch self {
            case .docker: "Docker Containers"
            case .digitalOcean: "DigitalOcean Droplets"
            case .codespaces: "GitHub Codespaces"
            case .coder: "Coder Workspaces"
            case .workstations: "Google Cloud Workstations"
            case .compute: "Google Compute Engine VMs"
            case .aws: "AWS EC2 Instances"
            case .commands: "Your commands"
            }
        }

        var symbol: String {
            switch self {
            case .docker: "shippingbox"
            case .digitalOcean: "drop"
            case .codespaces: "chevron.left.forwardslash.chevron.right"
            case .coder: "terminal"
            case .workstations: "cloud"
            case .compute: "cpu"
            case .aws: "server.rack"
            case .commands: "apple.terminal"
            }
        }

        /// The list's groups, in order: a person looks first for the place their machines are
        /// (#6069). The same words as the web page's providerGroups.
        enum Group: String, CaseIterable, Identifiable {
            case cloud = "Cloud"
            case development = "Development environments"
            case yourMachine = "On a machine you have"
            case custom = "Custom"
            var id: String { rawValue }

            var kinds: [Kind] {
                switch self {
                case .cloud: [.digitalOcean, .compute, .aws]
                case .development: [.codespaces, .coder, .workstations]
                case .yourMachine: [.docker]
                case .custom: [.commands]
                }
            }
        }

        /// The row's one line (#6069), as the web page's choiceDescription.
        var summary: String {
            switch self {
            case .digitalOcean: DigitalOceanConnectWords.rowSummary
            case .compute: "VMs with a label, in one zone."
            case .aws: "Instances with a tag, in one region."
            case .codespaces: "Your codespaces, or the codespaces of one repository."
            case .coder: "Workspaces on your Coder deployment."
            case .workstations: "Workstations in one cluster."
            case .docker: "Containers on a machine that has docker."
            case .commands: "Your own commands to list, start, stop, make and delete machines."
            }
        }

        /// How to set up: its part of the docs, as the web page's choiceDocs.
        var docs: URL {
            let page = switch self {
            case .digitalOcean: "set-up-a-cloud-machine-provider/#digitalocean-droplets"
            case .compute: "set-up-a-cloud-machine-provider/#google-compute-engine-vms"
            case .aws: "set-up-a-cloud-machine-provider/#aws-ec2-instances"
            case .codespaces: "set-up-a-cloud-machine-provider/#github-codespaces"
            case .coder: "set-up-a-cloud-machine-provider/#coder-machines"
            case .workstations: "set-up-a-cloud-machine-provider/#google-cloud-workstations"
            case .docker, .commands: "start-machines-from-agents/#add-a-provider"
            }
            return URL(string: "how-to/\(page)", relativeTo: HelpSite.url)!.absoluteURL
        }

        /// What has no field of its own, through its CLI: one short line under the header (#6069).
        var needs: String {
            switch self {
            case .docker: "Needs docker on the machine that carries it."
            case .digitalOcean: "Needs doctl, signed in, on the machine that carries it."
            case .codespaces: "Needs gh, signed in, on the machine that carries it."
            case .coder: "Needs coder, signed in, and `coder config-ssh` run, on the machine that carries it."
            case .workstations: "Needs gcloud, signed in, on the machine that carries it."
            case .compute, .aws: "Nothing to install."
            case .commands: "The commands run on the machine that carries it, as you."
            }
        }

        /// Whether it can be reached through its API with a token, not only its CLI (#1119).
        var hasAPI: Bool { self == .digitalOcean || self == .codespaces || self == .coder }

        /// Whether a preset is an API one.
        static func byAPI(_ preset: String) -> Bool { preset.hasSuffix("-api") }

        /// The API preset's name and the secret its token goes in.
        var api: (preset: String, secret: String)? {
            switch self {
            case .digitalOcean: ("digitalocean-api", "DIGITALOCEAN_API_TOKEN")
            case .codespaces: ("codespaces-api", "GITHUB_TOKEN")
            case .coder: ("coder-api", "CODER_SESSION_TOKEN")
            default: nil
            }
        }

        /// Through its API, what has no field of its own (#6069), as the web page's kindNote.
        var apiNeeds: String? {
            switch self {
            case .digitalOcean: "Nothing to install."
            case .codespaces: "ssh still goes through gh on the machine that carries it."
            case .coder: "ssh still goes through coder on the machine that carries it."
            default: nil
            }
        }

        /// The help under the API token's field: the smallest scope that does the work.
        var tokenHelp: String? {
            switch self {
            case .digitalOcean: "Custom scopes: droplet read and update, and droplet create and delete to make machines."
            case .codespaces: "Fine-grained, with Codespaces lifecycle admin (read and write), or classic, with the codespace scope."
            case .coder: "Make one with `coder tokens create`."
            default: nil
            }
        }
    }

    @State private var kind: Kind?
    /// Use an Access Key… on the guided AWS Connect (#7802): the manual form, as before.
    @State private var manualAWS = false
    /// Use a Token or the GitHub CLI… (#7789): the manual Codespaces form.
    @State private var manualCodespaces = false
    @State private var name = ""
    // Presets
    @State private var containers = ""
    @State private var image = ""
    @State private var ssh = ""
    @State private var tag = "agents"
    @State private var user = "root"
    @State private var repo = ""
    @State private var cluster = ""
    @State private var config = ""
    @State private var region = ""
    // Through the API (#1119): the default for a kind that has one.
    @State private var byCLI = false
    @State private var token = ""
    @State private var deployment = ""
    @State private var accessKey = ""
    @State private var secretKey = ""
    @State private var folder = ""
    @State private var sshKey = ""
    @State private var serviceKey = ""
    @State private var serviceAccount = ""
    @State private var choosingKey = false
    // Your commands
    @State private var usesList = false
    @State private var workspace = ""
    @State private var listCommand = ""
    @State private var listColumns = "id name state"
    @State private var createCommand = ""
    @State private var deleteCommand = ""
    @State private var start = ""
    @State private var stop = ""
    @State private var status = ""
    // Secrets: entered once, never shown again.
    @State private var secrets: [Secret] = []
    @State private var showsSecrets = false
    @State private var working = false
    @State private var problem: String?
    /// The machine that carries it (#3496).
    @State private var carrier: MachineRef?

    struct Secret: Identifiable {
        let id = UUID()
        var name = ""
        var value = ""
    }

    var body: some View {
        Group {
            if kind == .coder, supportsGuidedCoder {
                CoderSetupSheet(control: control, step: .connect(reconnecting: nil), back: { kind = nil }, close: { dismiss() })
            } else if kind == .compute, control.supportsGuidedGoogle {
                GoogleSetupSheet(control: control, step: .connect(reconnecting: nil), back: { kind = nil }, close: { dismiss() })
            } else if kind == .codespaces, control.supportsGuidedCodespaces, !manualCodespaces {
                CodespacesSetupSheet(control: control, step: .connect(reconnecting: nil), back: { kind = nil },
                                     manual: { manualCodespaces = true }, close: { dismiss() })
            } else if kind == .aws, control.supportsGuidedAWS, !manualAWS {
                AWSSetupSheet(control: control, step: .connect(reconnecting: nil), back: { kind = nil },
                              manual: { manualAWS = true }, close: { dismiss() })
            } else if kind == .digitalOcean {
                DigitalOceanConnect(control: control, back: { kind = nil }, cancel: { dismiss() }) { added in
                    if let onAdded { onAdded(added) } else { dismiss() }
                }
            } else {
                PaperSheet(title: title) {
                    if let kind { form(kind) } else { grid }
                } actions: {
                    if let kind {
                        formActions(kind)
                    } else {
                        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                    }
                }
            }
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { carrier = ProviderCarrier.start(nil, choices: control.carriers) }
        // Back from the manual AWS form: AWS EC2 Instances is guided again.
        .onChange(of: kind) { _, now in if now == nil { manualAWS = false; manualCodespaces = false } }
    }

    private var supportsGuidedCoder: Bool {
        control.status?.capabilities?.contains(Capability.providersCoder1) == true
    }

    /// A kind's line: a guided one says what its guide does (W1).
    private func summary(_ each: Kind) -> String {
        if each == .coder, supportsGuidedCoder { return CoderSetupWords.rowSummary }
        if each == .aws, control.supportsGuidedAWS { return AWSSetupWords.rowSummary }
        if each == .compute, control.supportsGuidedGoogle { return GoogleSetupWords.rowSummary }
        if each == .codespaces, control.supportsGuidedCodespaces { return CodespacesSetupWords.rowSummary }
        return each.summary
    }

    private var title: String { kind.map { "Add \($0.title)" } ?? "Add a provider" }

    // MARK: Pick a kind

    /// Step 1 (#6069): a grouped list, a row per kind with its line, as Internet Accounts and the
    /// "add a data source" pages draw it. A click opens its form.
    private var grid: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("A provider starts and stops the machines that agents run on.")
                .appText(.supporting).foregroundStyle(.secondary)
            Form {
                ForEach(Kind.Group.allCases) { group in
                    Section(group.rawValue) {
                        ForEach(group.kinds) { each in
                            Button { choose(each) } label: { kindRow(each) }
                                .paperRowButton()
                                .accessibilityLabel(each.title)
                                .accessibilityHint(summary(each))
                        }
                    }
                }
            }
            .formStyle(.grouped)
            // All four groups at once where the screen has room; it scrolls where it has not.
            .frame(minHeight: 420, idealHeight: 760)
        }
    }

    private func kindRow(_ each: Kind) -> some View {
        HStack(spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: each.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(each.title)
                Text(summary(each))
                    .appText(.supporting).foregroundStyle(.secondary)
            }
            Spacer()
            // W1 (#6074): the guided kind says so.
            if each == .digitalOcean || (each == .coder && supportsGuidedCoder) || (each == .aws && control.supportsGuidedAWS)
                || (each == .compute && control.supportsGuidedGoogle) || (each == .codespaces && control.supportsGuidedCodespaces) {
                Text(DigitalOceanConnectWords.guidedChip).appText(.fine).foregroundStyle(.secondary)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .overlay(Capsule().strokeBorder(Paper.rule))
            }
            Image(icon: "chevron.right").foregroundStyle(.tertiary).accessibilityHidden(true)
        }
        .contentShape(Rectangle())
    }

    /// Step 2's header: the kind again, its one line and what has no field, and How to set up.
    private func kindHeader(_ kind: Kind) -> some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: kind.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(kind.title).fontWeight(.semibold)
                Text("\(kind.summary) \(kind.hasAPI && !byCLI ? kind.apiNeeds ?? "" : kind.needs)")
                    .appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer()
            Link("How to set up", destination: kind.docs).appText(.supporting)
        }
    }

    /// A field with its help under it (#6069), not one paragraph of needs under the form.
    private func field<Control: View>(_ title: String, help: String? = nil, @ViewBuilder _ control: () -> Control) -> some View {
        LabeledContent(title) {
            VStack(alignment: .leading, spacing: 3) {
                control().labelsHidden()
                if let help {
                    Text(help).appText(.fine).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func choose(_ each: Kind) {
        kind = each
        problem = nil
        byCLI = false
        user = switch each {
        case .aws: "ec2-user"
        case .compute: "agents"
        default: "root"
        }
        if each == .compute { region = "" }
        name = switch each {
        case .docker: "Docker Containers on this Mac"
        case .commands: ""
        default: each.title
        }
    }

    // MARK: Its form

    @ViewBuilder
    private func form(_ kind: Kind) -> some View {
        kindHeader(kind)
        Form {
            if kind.hasAPI {
                Section { reachPicker }
            }
            Section("Provider") {
                TextField("Name", text: $name)
                CarrierPicker(control: control, carrier: $carrier)
            }
            switch kind {
            case .docker:
                Section("Machines") {
                    field("Containers", help: "Empty: the containers labelled agents.workspace.") {
                        TextField("Containers", text: $containers, prompt: Text("agents-devbox, other"))
                    }
                    TextField("ssh", text: $ssh, prompt: Text("alex@127.0.0.1 -p 2222"))
                    field("Image", help: "For New Machine… and Delete Machine…: an image that keeps running and has curl. Empty: it only lists.") {
                        TextField("Image", text: $image, prompt: Text("agents-devbox:latest"))
                            .disabled(!trimmed(containers).isEmpty)
                    }
                }
            case .digitalOcean:
                if !byCLI {
                    Section("Access") {
                        field("API token", help: kind.tokenHelp) { SecureField("API token", text: $token, prompt: Text("Required")) }
                    }
                }
                Section("Machines") {
                    TextField("Droplets tagged", text: $tag)
                    TextField("ssh as", text: $user)
                }
            case .codespaces:
                if !byCLI {
                    Section("Access") {
                        field("Token", help: kind.tokenHelp) { SecureField("Token", text: $token, prompt: Text("Required")) }
                    }
                }
                Section("Machines") {
                    field("Repository", help: "Empty: every codespace of yours.") {
                        TextField("Repository", text: $repo, prompt: Text("owner/repo"))
                    }
                }
            case .coder:
                if !byCLI {
                    Section("Access") {
                        TextField("Deployment", text: $deployment, prompt: Text(verbatim: "https://coder.example.com"))
                        field("Session token", help: kind.tokenHelp) { SecureField("Session token", text: $token, prompt: Text("Required")) }
                    }
                }
            case .workstations:
                Section("Machines") {
                    TextField("Cluster", text: $cluster)
                    TextField("Configuration", text: $config)
                    TextField("Region", text: $region)
                    TextField("Project", text: $folder, prompt: Text("gcloud’s default"))
                    field("ssh", help: "A host in your ssh config that reaches the workstation’s port 22 through `gcloud workstations start-tcp-tunnel`.") {
                        TextField("ssh", text: $ssh, prompt: Text("A host in your ssh config"))
                    }
                }
            case .compute:
                Section("Access") {
                    field("Service account key", help: "A role with compute.instances list, start and stop; New Machine… needs more (How to set up).") {
                        HStack {
                            Text(serviceAccount.isEmpty ? "None" : serviceAccount).foregroundStyle(.secondary)
                            Button("Choose Key File…") { choosingKey = true }
                        }
                    }
                }
                Section("Machines") {
                    TextField("Project", text: $folder)
                    TextField("Zone", text: $region, prompt: Text("us-west1-b"))
                    TextField("VMs labelled", text: $tag)
                    field("ssh as", help: "ssh goes to each VM’s external address: the network must let in port 22.") {
                        TextField("ssh as", text: $user)
                    }
                    TextField("ssh key for new VMs", text: $sshKey, prompt: Text(verbatim: "ssh-ed25519 AAAA…"))
                }
            case .aws:
                Section("Access") {
                    field("Access key ID", help: "An IAM user’s key. Its policy: ec2:DescribeInstances, and ec2:StartInstances and ec2:StopInstances on tagged instances only (How to set up).") {
                        TextField("Access key ID", text: $accessKey, prompt: Text("Required"))
                    }
                    SecureField("Secret access key", text: $secretKey, prompt: Text("Required"))
                }
                Section("Machines") {
                    TextField("Region", text: $region, prompt: Text("us-east-1"))
                    TextField("Instances tagged", text: $tag)
                    TextField("ssh as", text: $user)
                }
            case .commands:
                commandsForm
            }
            if !(kind.hasAPI && !byCLI), kind != .aws, kind != .compute { secretsSection }
        }
        .formStyle(.grouped)
        .fileImporter(isPresented: $choosingKey, allowedContentTypes: [.json]) { result in
            guard case .success(let file) = result else { return }
            readServiceKey(file)
        }
        if let problem {
            SheetNote(text: problem, reservesSpace: false)
        }
        // One foot (#6069): where the secrets go, in fine print, then Back, Cancel and Add.
        Text(ProviderCarrier.secretsFoot(control.carriers.first { $0.id == carrier }?.name))
            .appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder
    private func formActions(_ kind: Kind) -> some View {
        Button("Back") {
            self.kind = nil
            problem = nil
        }
        .disabled(working)
        .buttonStyle(.paper)
        Spacer()
        Button("Cancel") { dismiss() }
            .keyboardShortcut(.cancelAction)
            .buttonStyle(.paper)
        Button { add(kind) } label: {
            if working {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("Checking…")
                }
            } else {
                Text("Add")
            }
        }
        .keyboardShortcut(.defaultAction)
        .disabled(working || name.trimmingCharacters(in: .whitespaces).isEmpty || carrier == nil
                  || (kind.hasAPI && !byCLI && token.isEmpty)
                  || (kind == .aws && (trimmed(accessKey).isEmpty || secretKey.isEmpty || trimmed(region).isEmpty))
                  || (kind == .compute && (serviceKey.isEmpty || trimmed(folder).isEmpty || trimmed(region).isEmpty)))
            .buttonStyle(.paperProminent)
    }

    /// A Google service account's JSON key, read once: only its email is shown.
    private func readServiceKey(_ file: URL) {
        let opened = file.startAccessingSecurityScopedResource()
        defer { if opened { file.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: file),
              let email = (try? JSONValue.parse(data))?.objectValue?["client_email"]?.stringValue else {
            problem = "That file is not a service account’s JSON key."
            return
        }
        serviceKey = String(decoding: data, as: UTF8.self)
        serviceAccount = email
        problem = nil
    }

    /// API or CLI, for a kind that has both: the API first, as it needs nothing installed.
    private var reachPicker: some View {
        Picker("Connect with", selection: $byCLI) {
            Text("Its API").tag(false)
            Text("Its CLI").tag(true)
        }
        .pickerStyle(.segmented)
    }

    private var commandsForm: some View {
        Section("Commands") {
            Picker("Machines", selection: $usesList) {
                Text("One machine").tag(false)
                Text("From a list").tag(true)
            }
            .pickerStyle(.segmented)
            if usesList {
                field("List", help: "Print one machine per line.") {
                    TextField("List", text: $listCommand)
                }
                field("Columns", help: "Separate names with spaces. Use id for the machine ID, name for its name, and state for running or stopped.") {
                    TextField("Columns", text: $listColumns)
                }
            } else {
                TextField("Machine", text: $workspace, prompt: Text("devstack"))
            }
            TextField("ssh", text: $ssh, prompt: Text("devstack-1.cws"))
            TextField("Start", text: $start, prompt: Text(verbatim: usesList ? "cws start ${id}" : "cws start devstack-1"))
            TextField("Stop", text: $stop, prompt: Text(verbatim: usesList ? "cws stop ${id}" : "cws stop devstack-1"))
            if usesList {
                field("Create", help: "Optional. Use ${name} for the name in List. Use ${firstBoot} to install Dragon Rider and ${rootBoot} for the root setup script file.") {
                    TextField("Create", text: $createCommand)
                }
                field("Delete", help: "Optional. Use ${id} or another column to identify the machine.") {
                    TextField("Delete", text: $deleteCommand)
                }
            } else {
                TextField("Status", text: $status, prompt: Text("Optional: prints running or stopped"))
            }
        }
    }

    @ViewBuilder
    private var secretsSection: some View {
        Section {
            // Closed at first (#6069): most kinds need none.
            DisclosureGroup("Secrets (optional)", isExpanded: $showsSecrets) {
                ForEach($secrets) { $secret in
                    HStack {
                        TextField("Name", text: $secret.name, prompt: Text("TOKEN")).frame(maxWidth: 180)
                        SecureField("Value", text: $secret.value)
                        Button {
                            secrets.removeAll { $0.id == secret.id }
                        } label: {
                            Image(icon: "minus.circle")
                        }
                        .paperIconButton(.borderless)
                        .accessibilityLabel("Remove \(secret.name.isEmpty ? "this secret" : secret.name)")
                    }
                }
                Button("Add Secret") { secrets.append(Secret()) }
                Text("Given to the provider as environment. Kept on the machine that carries it, never shown again.")
                    .appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: Adding

    private func add(_ kind: Kind) {
        let request: DaemonAPI.ProviderAdd
        do {
            request = try self.request(kind)
        } catch {
            problem = "\(error)"
            return
        }
        working = true
        problem = nil
        let before = Set(control.providers.map(\.id))
        Task {
            let refused = await control.addProvider(request)
            working = false
            if let refused {
                problem = refused
            } else {
                if let onAdded {
                    onAdded(control.providers.first { !before.contains($0.id) }?.id)
                } else {
                    dismiss()
                }
            }
        }
    }

    struct Wrong: Error, CustomStringConvertible { var description: String }

    private var givenSecrets: [String: String] {
        Dictionary(secrets.filter { !trimmed($0.name).isEmpty }.map { (trimmed($0.name), $0.value) }) { $1 }
    }

    private func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Your commands, as the fields hold them.
    private func commandsJSON() throws -> JSONValue {
        guard !trimmed(start).isEmpty, !trimmed(stop).isEmpty else {
            throw Wrong(description: "Enter the Start and Stop commands.")
        }
        var entry: [String: JSONValue] = ["start": .string(trimmed(start)), "stop": .string(trimmed(stop))]
        if !trimmed(ssh).isEmpty { entry["ssh"] = .string(trimmed(ssh)) }
        if usesList {
            let columns = listColumns.split(whereSeparator: \.isWhitespace).map(String.init)
            guard !trimmed(listCommand).isEmpty else {
                throw Wrong(description: "Enter the List command.")
            }
            guard columns.contains("id"), Set(columns).count == columns.count else {
                throw Wrong(description: "Include id in Columns and use each column name once.")
            }
            entry["list"] = .string(trimmed(listCommand))
            entry["columns"] = .array(columns.map(JSONValue.string))
            if !trimmed(createCommand).isEmpty { entry["create"] = .string(trimmed(createCommand)) }
            if !trimmed(deleteCommand).isEmpty { entry["delete"] = .string(trimmed(deleteCommand)) }
            return .object(entry)
        }
        guard !trimmed(workspace).isEmpty else {
            throw Wrong(description: "Enter the machine name.")
        }
        entry["name"] = .string(trimmed(workspace))
        if !trimmed(status).isEmpty { entry["status"] = .string(trimmed(status)) }
        return ["workspaces": [.object(entry)]]
    }

    private func request(_ kind: Kind) throws -> DaemonAPI.ProviderAdd {
        var request = try form(for: kind)
        request.machine = carrier
        return request
    }

    private func form(for kind: Kind) throws -> DaemonAPI.ProviderAdd {
        var given = givenSecrets
        let name = trimmed(self.name)
        var commands: [String: JSONValue] = [:]
        if let api = kind.api, !byCLI {
            // The token goes in only as the provider's secret, never in its configuration.
            given = [api.secret: token]
            commands = ["preset": .string(api.preset)]
            switch kind {
            case .digitalOcean:
                commands["tag"] = .string(trimmed(tag))
                commands["user"] = .string(trimmed(user).isEmpty ? "root" : trimmed(user))
            case .codespaces:
                if !trimmed(repo).isEmpty { commands["repo"] = .string(trimmed(repo)) }
            default:
                guard !trimmed(deployment).isEmpty else { throw Wrong(description: "Give the deployment’s address.") }
                commands["url"] = .string(trimmed(deployment))
            }
            return DaemonAPI.ProviderAdd(name: name, kind: .commands, commands: .object(commands), secrets: given)
        }
        switch kind {
        case .docker:
            let names = containers.split(separator: ",").map { trimmed(String($0)) }.filter { !$0.isEmpty }
            commands = ["preset": "docker"]
            if !names.isEmpty { commands["containers"] = .array(names.map(JSONValue.string)) }
            if names.isEmpty, !trimmed(image).isEmpty { commands["image"] = .string(trimmed(image)) }
            if !trimmed(ssh).isEmpty { commands["ssh"] = .string(trimmed(ssh)) }
        case .digitalOcean:
            commands = ["preset": "doctl", "tag": .string(trimmed(tag)), "user": .string(trimmed(user).isEmpty ? "root" : trimmed(user))]
        case .codespaces:
            commands = ["preset": "codespaces"]
            if !trimmed(repo).isEmpty { commands["repo"] = .string(trimmed(repo)) }
        case .coder:
            commands = ["preset": "coder"]
        case .aws:
            // The keys go in only as the provider's secrets, never in its configuration.
            commands = ["preset": "aws-ec2-api", "region": .string(trimmed(region)),
                        "tag": .string(trimmed(tag).isEmpty ? "agents" : trimmed(tag)),
                        "user": .string(trimmed(user).isEmpty ? "ec2-user" : trimmed(user))]
            return DaemonAPI.ProviderAdd(name: name, kind: .commands, commands: .object(commands),
                                         secrets: ["AWS_ACCESS_KEY_ID": trimmed(accessKey), "AWS_SECRET_ACCESS_KEY": secretKey])
        case .compute:
            // The key goes in only as the provider's secret, never in its configuration.
            commands = ["preset": "gcp-compute-api", "project": .string(trimmed(folder)), "zone": .string(trimmed(region)),
                        "label": .string(trimmed(tag).isEmpty ? "agents" : trimmed(tag)),
                        "user": .string(trimmed(user).isEmpty ? "agents" : trimmed(user))]
            if !trimmed(sshKey).isEmpty { commands["sshKeys"] = [.string(trimmed(sshKey))] }
            return DaemonAPI.ProviderAdd(name: name, kind: .commands, commands: .object(commands),
                                         secrets: ["GOOGLE_SERVICE_ACCOUNT_KEY": serviceKey])
        case .workstations:
            commands = ["preset": "gcloud-workstations", "cluster": .string(trimmed(cluster)),
                        "config": .string(trimmed(config)), "region": .string(trimmed(region))]
            if !trimmed(folder).isEmpty { commands["project"] = .string(trimmed(folder)) }
            if !trimmed(ssh).isEmpty { commands["ssh"] = .string(trimmed(ssh)) }
        case .commands:
            return DaemonAPI.ProviderAdd(name: name, kind: .commands, commands: try commandsJSON(), secrets: given)
        }
        return DaemonAPI.ProviderAdd(name: name, kind: .commands, commands: .object(commands), secrets: given)
    }
}

/// Edit… on a preset's card (#1932), as the web page's: its name, and for an API preset its
/// token or keys again, when one ends or is rotated. A secret left empty keeps the one it has;
/// `providers/update` keeps the configuration, so nothing is unlinked.
struct EditProviderSheet: View {
    @Environment(\.dismiss) private var dismiss
    let control: ControlSettingsModel
    let provider: DaemonAPI.ProviderSummary

    @State private var name = ""
    @State private var values: [String: String] = [:]
    @State private var serviceAccount = ""
    @State private var choosingKey = false
    @State private var working = false
    @State private var problem: String?
    /// The machine that carries it (#3496): another one asks for its secrets again.
    @State private var carrier: MachineRef?

    /// A secret the form asks for again: its label, the secret's name, and whether it is hidden.
    struct Field: Hashable {
        var label: String
        var secret: String
        var hidden = true
    }

    /// The secrets a preset reads; none for a CLI preset, which only has its name to edit.
    static func fields(_ preset: String?) -> [Field] {
        switch preset {
        case "digitalocean-api": [Field(label: "API token", secret: "DIGITALOCEAN_API_TOKEN")]
        case "codespaces-api": [Field(label: "Token", secret: "GITHUB_TOKEN")]
        case "coder-api": [Field(label: "Session token", secret: "CODER_SESSION_TOKEN")]
        case "aws-ec2-api": [Field(label: "Access key ID", secret: "AWS_ACCESS_KEY_ID", hidden: false),
                             Field(label: "Secret access key", secret: "AWS_SECRET_ACCESS_KEY")]
        case "gcp-compute-api": [Field(label: "Service account key", secret: "GOOGLE_SERVICE_ACCOUNT_KEY")]
        default: []
        }
    }

    /// What Save sends: the name, only the secrets given, so an empty one is kept, and the
    /// machine to carry it when that is another one.
    static func request(_ provider: DaemonAPI.ProviderSummary, name: String,
                        values: [String: String], carrier: MachineRef? = nil) -> DaemonAPI.ProviderAdd {
        var secrets: [String: String] = [:]
        for field in fields(provider.preset) {
            let value = values[field.secret] ?? ""
            // A key is what it is: only a shown ID is trimmed.
            let given = field.hidden ? value : value.trimmingCharacters(in: .whitespacesAndNewlines)
            if !given.isEmpty { secrets[field.secret] = given }
        }
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return DaemonAPI.ProviderAdd(id: provider.id, name: trimmed.isEmpty ? provider.name : trimmed,
                                     kind: .commands,
                                     machine: ProviderCarrier.moves(provider, to: carrier) ? carrier : nil,
                                     secrets: secrets)
    }

    var body: some View {
        let fields = Self.fields(provider.preset)
        let moving = ProviderCarrier.moves(provider, to: carrier)
        let keep = moving ? "Give it again" : "Keep the one it has"
        PaperSheet(title: "Edit \(provider.name)") {
            Form {
                Section("Provider") {
                    TextField("Name", text: $name)
                    CarrierPicker(control: control, carrier: $carrier, current: provider)
                }
                if !fields.isEmpty {
                    Section("Access") {
                        ForEach(fields, id: \.self) { field in
                            if field.secret == "GOOGLE_SERVICE_ACCOUNT_KEY" {
                                LabeledContent(field.label) {
                                    HStack {
                                        Text(serviceAccount.isEmpty ? keep : serviceAccount).foregroundStyle(.secondary)
                                        Button("Choose Key File…") { choosingKey = true }
                                    }
                                }
                            } else if field.hidden {
                                SecureField(field.label, text: binding(field.secret), prompt: Text(keep))
                            } else {
                                TextField(field.label, text: binding(field.secret), prompt: Text(keep))
                            }
                        }
                    }
                }
            }
            .formStyle(.grouped)
            .fileImporter(isPresented: $choosingKey, allowedContentTypes: [.json]) { result in
                guard case .success(let file) = result else { return }
                readServiceKey(file)
            }
            let to = control.carriers.first { $0.id == carrier }?.name ?? provider.machineName
            Text(fields.isEmpty ? "Its CLI signs in on the machine that carries it."
                 : moving ? "\(ProviderCarrier.movedNote) \(ProviderCarrier.secretsFoot(to)) Its machines stay linked."
                 : "Leave a field empty to keep the one it has. \(ProviderCarrier.secretsFoot(to)) Its machines stay linked.")
                .appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            SheetNote(text: problem)
        } actions: {
            if working { ProgressView().controlSize(.small) }
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button("Save") { save() }
                .keyboardShortcut(.defaultAction)
                .disabled(working)
                .buttonStyle(.paperProminent)
        }
        .frame(width: Paper.SheetWidth.regular)
        .onAppear {
            name = provider.name
            carrier = ProviderCarrier.start(provider, choices: control.carriers)
        }
    }

    private func binding(_ secret: String) -> Binding<String> {
        Binding(get: { values[secret] ?? "" }, set: { values[secret] = $0 })
    }

    /// A Google service account's JSON key, read once: only its email is shown.
    private func readServiceKey(_ file: URL) {
        let opened = file.startAccessingSecurityScopedResource()
        defer { if opened { file.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: file),
              let email = (try? JSONValue.parse(data))?.objectValue?["client_email"]?.stringValue else {
            problem = "That file is not a service account’s JSON key."
            return
        }
        values["GOOGLE_SERVICE_ACCOUNT_KEY"] = String(decoding: data, as: UTF8.self)
        serviceAccount = email
        problem = nil
    }

    private func save() {
        working = true
        problem = nil
        Task {
            let refused = await control.addProvider(Self.request(provider, name: name, values: values, carrier: carrier))
            working = false
            if let refused { problem = refused } else { dismiss() }
        }
    }
}

/// Carried by (#3496): the person's online machines that can carry a provider, this Mac first.
/// With `current`, Edit…'s: the one that carries it now shows, offline or not.
struct CarrierPicker: View {
    let control: ControlSettingsModel
    @Binding var carrier: MachineRef?
    var current: DaemonAPI.ProviderSummary?

    var body: some View {
        let choices = control.carriers
        if choices.isEmpty, current?.machine == nil {
            LabeledContent("Carried by") {
                Text(ProviderCarrier.noneOnline).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        } else {
            Picker("Carried by", selection: $carrier) {
                if let current, let machine = current.machine, !choices.contains(where: { $0.id == machine }) {
                    Text("\(current.machineName ?? "Its machine") (offline)").tag(Optional(machine))
                }
                ForEach(choices) { host in
                    Text(host.id == control.thisMacHost?.id ? "\(host.name) (this Mac)" : host.name).tag(Optional(host.id))
                }
            }
        }
    }
}

/// Keeps the connection (W2 of #6074 and #7801): with no machine, `none`; with one, its name;
/// with more, a picker. `help` says what stays on the machine.
struct CarrierKeeper<None: View>: View {
    let control: ControlSettingsModel
    @Binding var carrier: MachineRef?
    let title: String
    let help: String
    var disabled = false
    @ViewBuilder var none: () -> None

    var body: some View {
        let choices = control.carriers
        if choices.isEmpty {
            LabeledContent(title) { none() }
        } else if choices.count == 1, let only = choices.first {
            LabeledContent(title) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(only.name)
                    Text(help).appText(.fine).foregroundStyle(.secondary)
                }
            }
        } else {
            LabeledContent(title) {
                VStack(alignment: .leading, spacing: 3) {
                    CarrierPicker(control: control, carrier: $carrier).labelsHidden()
                    Text(help).appText(.fine).foregroundStyle(.secondary)
                }
            }
            .disabled(disabled)
        }
    }
}

/// Link to Machine… (#691, layouts.md L5): a provider's workspace for a host that is already
/// one. A workspace another host has is shown, greyed, as that host's.
struct LinkWorkspaceSheet: View {
    @Environment(\.dismiss) private var dismiss
    let control: ControlSettingsModel
    let host: DaemonAPI.ControlMachine

    @State private var chosen: String?
    @State private var startWhenUsed = true
    @State private var stopWhenIdle = WorkspaceLink.defaultIdleMinutes
    /// The host key to trust first, for a machine that joined with the command (#3379).
    @State private var fingerprint: String?
    @State private var working = false

    /// What a new host key is said with, here and on the providers page.
    static func trustNote(_ fingerprint: String) -> String {
        "This machine’s host key is new to the control plane: \(fingerprint). Link only if this is the key the machine shows (ssh-keygen -lf on its host key): its provider starts it over ssh with this key."
    }

    var body: some View {
        PaperSheet(title: "Link \(host.name) to a provider’s machine") {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(control.providers) { provider in
                        Text(provider.name).appText(.reading).fontWeight(.semibold)
                        ForEach(provider.workspaces) { workspace in
                            row(provider, workspace)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 280)
            Toggle("Start when used", isOn: $startWhenUsed)
                .toggleStyle(.switch)
                .accessibilityLabel("Start when used")
            Picker("Stop when idle", selection: $stopWhenIdle) {
                ForEach(MachineProviderWords.idleChoices, id: \.minutes) { Text($0.label).tag($0.minutes) }
            }
            .fixedSize()
            if let fingerprint {
                Text(Self.trustNote(fingerprint))
                    .appText(.supporting)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } actions: {
            if working { ProgressView().controlSize(.small) }
            Spacer()
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(fingerprint == nil ? "Link" : "Trust and Link") { link() }
                .keyboardShortcut(.defaultAction)
                .disabled(chosen == nil || working)
                .buttonStyle(.paperProminent)
        }
        .frame(width: Paper.SheetWidth.regular)
    }

    private func key(_ provider: DaemonAPI.ProviderSummary, _ workspace: DaemonAPI.MachineInfo) -> String {
        "\(provider.id.rawValue)/\(workspace.id)"
    }

    private func row(_ provider: DaemonAPI.ProviderSummary, _ workspace: DaemonAPI.MachineInfo) -> some View {
        let other = workspace.host.flatMap { id in control.hosts.first { $0.id == id }?.name }
        let selected = chosen == key(provider, workspace)
        return Button {
            if chosen != key(provider, workspace) { fingerprint = nil }
            chosen = key(provider, workspace)
        } label: {
            HStack(spacing: 8) {
                Image(icon: selected ? "largecircle.fill.circle" : "circle").accessibilityHidden(true)
                Text(workspace.name).appText(.reading)
                Text(other.map { "linked to \($0)" } ?? workspace.state.capitalized)
                    .appText(.supporting).foregroundStyle(.secondary)
                Spacer()
            }
            .contentShape(Rectangle())
        }
        .paperRowButton()
        .disabled(other != nil)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .padding(.leading, 12)
    }

    private func link() {
        guard let chosen, let slash = chosen.firstIndex(of: "/") else { return }
        let provider = ProviderID(rawValue: String(chosen[..<slash]))
        let workspace = String(chosen[chosen.index(after: slash)...])
        working = true
        Task {
            let shown = await control.link(host.id, to: provider, workspace: workspace,
                                           startWhenUsed: startWhenUsed, stopWhenIdleMinutes: stopWhenIdle,
                                           trust: fingerprint)
            working = false
            if let shown {
                fingerprint = shown
                return
            }
            dismiss()
        }
    }
}
