import AgentsKitCore
import AppKit
import SwiftUI

/// The Settings window (055, look/ frames A–G): one rail down the left and the chosen pane
/// beside it. It opens at one size for every pane, so choosing another never makes the
/// window jump, and it can be resized larger than that. The rail has one row for each pane
/// (#1076), grouped by subject (#2157): You (#3998), This app, Agents (#2957), Machines and Control plane. Agent Runtimes
/// and Agent Configuration list their own pages in a column inside the pane. Machines' pages, This Mac and
/// Auto-detect, are rows of the rail (#7271).
struct SettingsWindow: View {
    @Environment(AppModel.self) private var model
    /// The main window's requests: a folder's line in Agents ▸ Policy opens its Project Settings there (#6534).
    @Environment(WindowRequests.self) private var requests: WindowRequests?
    @Environment(\.openWindow) private var openWindow
    @AppStorage("settingsPane", store: WindowDefaults.store) private var paneRaw = SettingsPane.appearance.rawValue
    @AppStorage("settingsSharedPage", store: WindowDefaults.store) private var sharedPageRaw = AgentConfigurationPage.overview.rawValue
    @AppStorage("settingsRuntimeID", store: WindowDefaults.store) private var runtimeIDRaw = RuntimeCatalog.claude.id
    /// Agent Configuration's snapshot lives here, not in its pane, so it is kept while another
    /// pane is chosen. Asked for when the window appears, when it is chosen, and whenever the app comes
    /// back to the front, which is when an edit made elsewhere shows.
    @State private var sharedSnapshot: DaemonAPI.SharedSnapshot?
    /// A Skills, Personas or Workflows file has edits not saved: another pane asks first (#2745).
    @State private var unsaved = false
    @State private var leaving: UnsavedLeave?
    /// Settings ▸ Control plane's own view of the control plane, while the window has one
    /// (058). Without one, Devices and Servers are listed as they always were.
    @State private var control: ControlSettingsModel? = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
    /// The rail's search, with the `settings-sharpened` flag on (#8751).
    @State private var query = ""
    @FocusState private var searchFocused: Bool
    /// Settings ▸ Machines ▸ Add Machine… (#8752): the sheet over this window.
    @State private var addingMachine = false

    /// The size it opens at, and the smallest it will go. A larger window gives the extra
    /// room to the detail on Agent Configuration, and to the empty space beside a form pane, which
    /// stays one column.
    static let size = CGSize(width: 1_000, height: 640)

    private var pane: Binding<SettingsPane> {
        Binding(
            get: {
                let kept = SettingsPane(rawValue: paneRaw) ?? .appearance
                // Secrets (#8751), Machines and Warm pools (#8752) are panes only with the flag on.
                guard kept.sharpenedOnly, !sharpened else { return kept }
                return switch kept {
                case .yourMachines: .machines
                case .warmPools: .providers
                default: .appearance
                }
            },
            set: { paneRaw = $0.rawValue })
    }

    /// App Settings on the approved design (#8751, epic #8750).
    private var sharpened: Bool { model.flags.isOn(.settingsSharpened) }

    /// The pane the rail chooses: another asks first when edits are not saved (#2745).
    private var choosing: Binding<SettingsPane> {
        Binding(get: { pane.wrappedValue },
                set: { next in
                    guard next != pane.wrappedValue else { return }
                    $leaving.leave(unsaved: unsaved) { pane.wrappedValue = next }
                })
    }

    /// The rail's groups with the flag on, and in each the panes that show and match the search.
    private var railGroups: [SettingsRailGroup] {
        SettingsScope.allCases.compactMap { scope in
            let panes = scope.panes(sharpened: true).filter(shows).filter {
                SettingsSearch.shows(title: $0.title, group: scope.title, keywords: $0.searchWords, for: query)
            }
            guard !panes.isEmpty else { return nil }
            // Machines' last panes go under More (#8752).
            let more = Set(SettingsPane.moreMachines)
            return SettingsRailGroup(scope: scope, panes: panes.filter { !more.contains($0) },
                                     more: panes.filter { more.contains($0) })
        }
    }

    private var minimum: CGSize { sharpened ? Self.sharpenedSize : Self.size }

    private var sharedPage: Binding<AgentConfigurationPage> {
        Binding(
            get: { AgentConfigurationPage(rawValue: sharedPageRaw) ?? .overview },
            set: { sharedPageRaw = $0.rawValue })
    }

    private var runtimeID: Binding<String> {
        Binding(
            get: {
                let known = Set(model.runtimes.map(\.id)).union([LevelWords.autoID])
                if known.contains(runtimeIDRaw) { return runtimeIDRaw }
                return model.runtimes.first?.id ?? RuntimeCatalog.claude.id
            },
            set: { runtimeIDRaw = $0 })
    }

    var body: some View {
        Group {
            if sharpened { sharpenedBody } else { classicBody }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .discardUnsavedQuestion($leaving)
        .frame(minWidth: minimum.width, idealWidth: Self.size.width,
               maxWidth: .infinity,
               minHeight: minimum.height, idealHeight: Self.size.height,
               maxHeight: .infinity)
        .background(Paper.ground)
        // Links in the accent, not macOS's link blue, as in the main window (#156).
        .tint(Paper.accent)
        // The Settings scene draws a window with no grow box, and ignores
        // windowResizability, so the mask is set on the window itself.
        .background(SettingsGrowBox(floor: minimum))
        .navigationTitle(pane.wrappedValue.title)
        .navigationTitle(title)
        .task {
            await model.refreshRuntimes()
            await refreshShared()
        }
        .task { await control?.start() }
        .sheet(isPresented: $addingMachine) {
            if let control { AddMachineSheet(control: control).paperSheet() }
        }
        .onDisappear { control?.stop() }
        // Forget This Mac (#344) leaves no control plane to show; a new pairing brings one.
        .onChange(of: model.needsFirstRun) { _, unpaired in remakeControl(unpaired: unpaired) }
        // Moved to another control plane (#4228), never unpaired on the way.
        .onChange(of: model.controlPlaneMoves) { remakeControl(unpaired: model.needsFirstRun) }
        // Asked for from elsewhere in the app: a link that names a Settings pane.
        .onChange(of: model.settingsPaneAsked, initial: true) { _, asked in
            guard let asked else { return }
            pane.wrappedValue = asked
            model.settingsPaneAsked = nil
            // A file for the editor (#2803): its page, unless edits not saved hold this one.
            if asked == .agentConfiguration, let file = model.agentConfigFileAsked, file.folder == nil {
                let wanted = AgentConfigurationPage(file.kind)
                if sharedPage.wrappedValue == wanted || !unsaved {
                    sharedPage.wrappedValue = wanted
                } else {
                    model.agentConfigFileAsked = nil
                }
            }
        }
        .onChange(of: pane.wrappedValue) { _, chosen in
            if chosen == .agentConfiguration { Task { await refreshShared() } }
            // Leaving a pane whose edits may change a part that follows the person (#1760).
            Task { await model.keepFollowingParts() }
            if chosen == .runtimes { Task { await model.refreshRuntimes() } }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            Task {
                await refreshShared()
                if pane.wrappedValue == .runtimes { await model.refreshRuntimes() }
            }
        }
    }

    /// The window as it was before the flag: the accent rail and the scope line.
    private var classicBody: some View {
        HStack(spacing: 0) {
            SettingsRail(pane: choosing, shows: shows, warning: warning)
            Divider()
            VStack(alignment: .leading, spacing: 0) {
                // Each setting states its fixed scope (#2410).
                if let scope = scopeOnEveryMachine {
                    ScopeLine(onEveryMachine: scope)
                    Divider()
                }
                content
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            }
        }
    }

    /// The window on the approved design (#8751): the rail with its search, then the pane's
    /// head with "Same in every window" over the pane. A search with no match says where else
    /// settings are.
    private var sharpenedBody: some View {
        let groups = railGroups
        return HStack(spacing: 0) {
            SettingsSharpenedRail(pane: choosing, query: $query, groups: groups, warning: warning,
                                  needsYou: needsYou, focus: $searchFocused)
            Divider()
            VStack(alignment: .leading, spacing: 0) {
                if groups.isEmpty {
                    SettingsNoMatch(words: query) { query = "" }
                } else {
                    SettingsPaneHead(title: title, onEveryMachine: scopeOnEveryMachine, primary: primary)
                    Divider()
                    content
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                }
            }
        }
        // ⌘F searches (#8585, "Keys"): the window has no Find menu item of its own.
        .background {
            Button("Search Settings") { searchFocused = true }
                .keyboardShortcut("f", modifiers: .command)
                .hidden()
                .accessibilityHidden(true)
        }
    }

    /// The pane head's one primary: Machines' Add Machine… (#8752), which needs a control plane
    /// to add the machine to.
    private var primary: SettingsPanePrimary? {
        guard pane.wrappedValue == .yourMachines else { return nil }
        return SettingsPanePrimary(title: ProjectMenus.addMachine, enabled: control != nil,
                                   help: control == nil ? AddMachine.Words.needsControlPlane : nil) {
            addingMachine = true
        }
    }

    /// How many things a pane has that wait on the person: its count in the rail is yellow.
    private func needsYou(_ each: SettingsPane) -> Int {
        switch each {
        case .signIns: model.signIn.open().count
        case .secrets: model.userScope.offers.count
        case .channels: model.people.openLinks().count
        default: 0
        }
    }

    /// A folder's Project Settings ▸ Policy, on the main window (#6534), as a Stopped by a
    /// policy card opens it: the folder is selected, then the sheet asked for.
    private func openFolderPolicy(_ path: String, _ requests: WindowRequests) {
        let folder = URL(filePath: path)
        if model.selectedFolder?.standardizedFileURL != folder.standardizedFileURL { model.selectedFolder = folder }
        requests.projectSettings = .policy
        model.bringMainWindowForward(opening: openWindow)
    }

    /// The control plane's model for the window's pairing now, or none when it has none.
    private func remakeControl(unpaired: Bool) {
        control?.stop()
        control = unpaired ? nil : ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
        if unpaired, pane.wrappedValue.needsControlPlane { pane.wrappedValue = .appearance }
        if let control { Task { await control.start() } }
    }

    /// Whether the rail lists a pane: those of the control plane need one. Machine Providers
    /// stays when they are off there, and says why (#3113).
    private func shows(_ each: SettingsPane) -> Bool {
        switch each {
        // A person's own sign-ins (#995), a pane of its own as on the Remote (#2197).
        // People with no control plane would say it can't be reached: it lists Account only (#2258).
        // Auto-detect is the control plane's: it looks in the same paths on every machine (#7271).
        case .controlPlane, .clients, .people, .channels, .signIns, .policy, .providers, .autoDetect, .warmPools: control != nil
        // An admin's, and a member's in a group, who sees the groups they are in (#1761, #2076).
        case .groups: control != nil && model.people.showsGroups
        // An admin's: which providers people sign in with (#995).
        case .signIn: control != nil && model.people.you?.isAdmin == true
        // An admin's: a member sees only themselves, so no bots (#2132).
        case .bots: control != nil && model.people.you?.isAdmin == true
        // A machine's list (#7139): the machines are the control plane's.
        case .imageHosts: control != nil
        // The person's root.sh and setup.sh (#7512), on a Mac whose host reads them.
        case .machineScripts: model.showsMachineScriptsSettings
        // The person's secrets (#8751): from Status ▸ App-wide, a pane of its own with the flag on.
        case .secrets: sharpened
        // Your machines, with Add Machine… (#8752): This Mac is one, with no control plane too.
        case .yourMachines: sharpened
        default: true
        }
    }

    /// What a pane's rail row warns of, as its warning sign: Connectors' that one of the
    /// person's own does not answer, or a connection ended (#3998, was the sidebar's red icon).
    private func warning(_ each: SettingsPane) -> String? {
        each == .connectors ? model.connectorsWarning : nil
    }

    /// The part this pane edits, so it can state its fixed scope (#2410).
    private var scopeOnEveryMachine: Bool? {
        return switch pane.wrappedValue {
        case .agentsPolicy, .spending, .runtimes: true
        case .resources, .browser: false
        case .agentConfiguration: nil
        default: nil
        }
    }

    private var title: String {
        guard pane.wrappedValue == .runtimes else { return sharpened ? pane.wrappedValue.railTitle : pane.wrappedValue.title }
        if runtimeID.wrappedValue == LevelWords.autoID { return LevelWords.auto }
        return model.runtimes.first { $0.id == runtimeID.wrappedValue }?.runtime.name
            ?? SettingsPane.runtimes.title
    }

    @ViewBuilder
    private var content: some View {
        switch pane.wrappedValue {
        // The person's own (#3998), from the sidebar's Your setup (#3632, #3967).
        case .connectors: MCPServersView()
        // Through the window's own connection, which hears when they change (#1760).
        case .secrets: StatusSecretsView(kind: .secrets)
        case .appearance:
            if sharpened {
                PaperPaneColumn { AppearancePaperSettings() }
            } else {
                FormColumn { Form { AppearanceSettingsView() }.paperForm() }
            }
        // The archive switch is a rule of Agents ▸ Policy now (#2957, FR-023).
        case .sidebar: FormColumn { Form { SidebarSettingsSection() }.paperForm() }
        case .agentsPolicy:
            FormColumn {
                PolicyPane(host: model.policyHost, revision: model.policyRevision,
                           openOrganisationPolicy: control == nil ? nil : { pane.wrappedValue = .policy },
                           trailersBehind: model.machinesNotFollowingCommitTrailers,
                           openFolderPolicy: requests.map { requests in { path in openFolderPolicy(path, requests) } })
            }
        case .voice: FormColumn { Form { VoiceSettingsSection() }.paperForm() }
        case .earlyFeatures:
            FormColumn {
                Form {
                    EarlyFeaturesSection(said: model.partsMaturity)
                }
                .paperForm()
            }
        case .account: FormColumn { AccountSettingsView() }
        case .signIns:
            FormColumn {
                Form {
                    SignInsSection(control: model.controlRequests, controlKey: ControlConfig.controlKey, people: model.people)
                }
                .paperForm()
            }
        case .machines: FormColumn { MacSettingsView() }
        case .autoDetect:
            if let control { ControlSettingsView(control: control, page: .autoDetect, sharpened: sharpened) }
        case .machineScripts:
            // A window left on it when this Mac's host cannot read the scripts opens This Mac.
            if model.showsMachineScriptsSettings { FormColumn { MachineScriptsSettingsView() } } else { FormColumn { MacSettingsView() } }
        case .runtimes:
            HStack(spacing: 0) {
                RuntimePageList(runtimeID: runtimeID)
                // Auto's own page, first (#2658).
                if runtimeID.wrappedValue == LevelWords.autoID {
                    FormColumn { AutoSettingsView() }
                } else {
                    FormColumn { AgentRuntimesSettingsView(runtimeID: runtimeID.wrappedValue) }
                }
            }
        case .agentConfiguration: AgentConfigurationView(place: .you, snapshot: sharedSnapshot, page: sharedPage, refresh: { await refreshShared() },
                                                         unsaved: $unsaved)
        case .spending: FormColumn { CostSettingsView() }
        case .resources: FormColumn { ResourcesSettingsView() }
        case .browser: FormColumn { BrowserSettingsView() }
        case .imageHosts: FormColumn { ImageHostsSettingsView() }
        case .controlPlane:
            if let control { ControlSettingsView(control: control, page: .overview, sharpened: sharpened) }
        case .providers:
            if let control { ControlSettingsView(control: control, page: .providers, sharpened: sharpened) }
        case .yourMachines: YourMachinesPane()
        case .warmPools:
            if let control { WarmPoolsPane(control: control) }
        case .clients:
            if let control { ControlSettingsView(control: control, page: .clients, sharpened: sharpened) }
        case .people:
            // Through the window's own connection to the control plane, which hears when
            // people change (#994).
            FormColumn { PeoplePane(control: model.controlRequests, people: model.people) }
        case .bots:
            FormColumn { PeoplePane(control: model.controlRequests, people: model.people, kind: .bot) }
        case .groups:
            FormColumn { GroupsPane(control: model.controlRequests, state: model.people) }
        case .channels:
            // Through the window's own connection, which hears links change (#1762).
            FormColumn { ChannelsPane(control: model.controlRequests, people: model.people) }
        case .signIn:
            FormColumn { SignInPane(control: model.controlRequests, revision: model.people.revision) }
        case .policy:
            // The Console's admin pages the window does not draw open on the web page (#4939).
            FormColumn { OrgPolicyPane(control: model.controlRequests, people: model.people) }
                .environment(\.openWebPlace, OpenWebPlace { [control] place in
                    guard let control else { return "The control plane cannot be reached." }
                    return await control.openInBrowser(place: place)
                })
        }
    }

    private func refreshShared() async {
        if let fresh = await model.sharedSnapshot() { sharedSnapshot = fresh }
    }
}

/// The panes in each of the rail's groups (#1759).
extension SettingsScope {
    var panes: [SettingsPane] {
        switch self {
        // The person's connectors, on every machine of theirs (#3998).
        case .you: [.connectors]
        // How this app draws: Sidebar is kept on the Mac's host so every client draws the
        // same (#1033, #2079), but its subject is the app (#2157).
        // Notifications' limits are rules of Agents ▸ Policy now (#2957, FR-023).
        // Features (#6052): the features that are not GA, which the person can turn off.
        // Feature Flags (#6254): the features in work that the person turns on, on every client.
        case .thisApp: [.appearance, .sidebar, .voice, .earlyFeatures]
        // What agents may do, what they spend and what they take (#2957, FR-018).
        case .agents: [.agentsPolicy, .spending, .resources]
        // This Mac, then Auto-detect, each a row of its own (#7271).
        case .machines: [.machines, .autoDetect, .machineScripts, .runtimes, .browser, .imageHosts, .agentConfiguration]
        // Overview first (#7267), as on the web page; then the person's account, which is
        // shown with no control plane too, so it is first when Overview is not (#2157).
        case .controlPlane: [.controlPlane, .account, .signIns, .people, .bots, .groups, .channels, .signIn, .policy, .providers, .clients]
        }
    }
}

enum SettingsPane: String, Hashable, CaseIterable {
    /// Was General (#846), split in four: its raw value is what a window left open on it kept.
    case appearance = "general"
    case sidebar, account
    /// Agents ▸ Policy (#2957): the person's own layer of what agents may do. Took in
    /// Notifications' limits (#2805), whose window left open on it opens Appearance.
    case agentsPolicy
    /// Voice mode, its voice and its sounds (Alex, 2026-10-29): was in Appearance.
    case voice
    /// The feature flags in work, off by default (#6254), then the features that are not GA, each
    /// with its badge and a switch, on by default (#6052). One section since #6604: a window left
    /// open on the old Feature Flags pane opens Appearance.
    case earlyFeatures
    /// This Mac's own settings (#1759, #7271): the first row of Machines. Was the Mac pane: its
    /// raw value is what a window left open on it kept.
    case machines = "mac"
    /// Where the control plane looks for folders on every machine (#7271): was a page of Machines.
    case autoDetect
    /// The person's root.sh and setup.sh (#7512): was a page of Machines.
    case machineScripts
    case runtimes, spending, resources
    /// This Mac's browser, which agents drive (#3535): its sites with sign-ins and its download.
    case browser
    /// The hosts whose images a machine's Work pages load (#7139), behind the Image hosts flag.
    case imageHosts
    /// The control plane's Overview.
    case controlPlane
    /// The control plane's machine providers (#691) and its clients, pages of Control plane
    /// before #1759.
    case providers, clients
    /// Who uses the control plane, and the machines and clients that belong to them (#994).
    case people
    /// The bots that run the team's workflows (#1761), apart from the people (#2132).
    case bots
    /// Groups own machine providers (#1761).
    case groups
    /// Channel identities linked to people (#1762).
    case channels
    /// Which providers people sign in with (#995).
    case signIn
    /// Organisation Policy (#998, FR-024): the organisation's rules, read only, and the kill
    /// switch for an admin.
    case policy
    /// How this person signs in on their other clients (#995): Control plane ▸ Sign-ins, as
    /// the Remote and the page have it and every client's words name it (#2197, #2256). Was
    /// in Account.
    case signIns
    /// Was Shared (#754): the raw value is what a window left open on it kept.
    case agentConfiguration = "shared"
    /// The person's connectors (#589, #753): Settings ▸ You (#3998).
    case connectors
    /// The person's secrets (#8751): Settings ▸ You, with the `settings-sharpened` flag on.
    case secrets
    /// The person's machines, with Add Machine… and how Auto picks one (#8752): Settings ▸
    /// Machines ▸ Machines, with the flag on.
    case yourMachines
    /// Every provider's warm pools (#8752): were on each provider's card, a pane with the flag on.
    case warmPools

    /// A pane drawn only with a control plane to show: a window left on one moves away when
    /// the Mac is forgotten (#2258).
    var needsControlPlane: Bool {
        [.controlPlane, .autoDetect, .providers, .warmPools, .clients, .signIns, .people, .bots, .groups, .channels, .signIn, .policy]
            .contains(self)
    }

    var title: String {
        switch self {
        case .appearance: "Appearance"
        case .sidebar: "Sidebar"
        case .agentsPolicy: PolicyLayersWords.title
        case .voice: "Voice"
        case .earlyFeatures: EarlyFeaturesSection.title
        case .account: "Account"
        case .machines: "This Mac"
        case .autoDetect: ControlPage.autoDetect.title
        case .machineScripts: "Machine scripts"
        case .runtimes: "Agent Runtimes"
        case .agentConfiguration: "Agent Configuration"
        case .spending: "Cost"
        case .resources: "Resources"
        case .browser: BrowserSettingsWords.title
        case .imageHosts: ImageHostsWords.title
        case .controlPlane: "Overview"
        case .providers: "Machine Providers"
        case .clients: "Clients"
        case .people: "People"
        case .bots: BotWords.title
        case .groups: GroupWords.title
        case .channels: ChannelLinkWords.title
        case .signIn: SignInWords.paneTitle
        case .policy: OrgPolicyWords.title
        case .signIns: SignInWords.signInsTitle
        case .connectors: "Connectors"
        case .secrets: SecretsPage.title
        case .yourMachines: "Machines"
        case .warmPools: "Warm pools"
        }
    }

    var symbol: String {
        switch self {
        case .appearance: "paintbrush"
        case .sidebar: "sidebar.left"
        case .agentsPolicy: PolicyLayersWords.symbol
        case .voice: "waveform"
        case .earlyFeatures: "sparkles"
        case .account: "person.crop.circle"
        case .machines: "desktopcomputer"
        case .autoDetect: "magnifyingglass"
        case .machineScripts: "terminal"
        case .runtimes: "cpu"
        case .agentConfiguration: "square.on.square"
        case .spending: "dollarsign.circle"
        case .resources: "lock"
        case .browser: BrowserSettingsWords.symbol
        case .imageHosts: ImageHostsWords.symbol
        case .controlPlane: "point.3.connected.trianglepath.dotted"
        case .providers: "cloud"
        case .clients: "iphone"
        case .people: "person.2"
        case .bots: "gearshape.2"
        case .groups: "person.3"
        case .channels: "bubble.left.and.bubble.right"
        case .signIn: SignInWords.paneSymbol
        case .policy: OrgPolicyWords.symbol
        case .signIns: "person.badge.key"
        case .connectors: "server.rack"
        case .secrets: StatusSecretsKind.secrets.systemImage
        case .yourMachines: "display"
        case .warmPools: "square.stack.3d.up"
        }
    }
}

/// The Settings scene's window has no grow box, and `windowResizability` on that
/// scene does not give it one. SwiftUI also takes the resizable mask off again
/// after the window appears and whenever it is resized. The mask is put back at
/// the end of each turn of the run loop, which is after SwiftUI has set it, and
/// the content is kept from going below the size the window opens at.
private struct SettingsGrowBox: NSViewRepresentable {
    /// The least size of the content: smaller with the `settings-sharpened` flag on (#8751).
    let floor: CGSize

    func makeNSView(context: Context) -> NSView { SettingsGrowView(floor: floor) }
    func updateNSView(_ view: NSView, context: Context) {
        guard let view = view as? SettingsGrowView else { return }
        view.floor = floor
        view.apply()
    }
}

private final class SettingsGrowView: NSView {
    private var observer: CFRunLoopObserver?
    var floor: CGSize

    init(floor: CGSize) {
        self.floor = floor
        super.init(frame: .zero)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override var intrinsicContentSize: NSSize { NSSize(width: 0, height: 0) }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard window != nil else {
            if let observer {
                CFRunLoopRemoveObserver(CFRunLoopGetMain(), observer, .commonModes)
                self.observer = nil
            }
            return
        }
        apply()
        guard observer == nil else { return }
        let created = CFRunLoopObserverCreateWithHandler(
            nil, CFRunLoopActivity.beforeWaiting.rawValue, true, 0
        ) { [weak self] _, _ in
            self?.apply()
        }
        guard let created else { return }
        observer = created
        CFRunLoopAddObserver(CFRunLoopGetMain(), created, .commonModes)
    }

    override func layout() {
        super.layout()
        apply()
    }

    func apply() {
        guard let window else { return }
        if !window.styleMask.contains(.resizable) { window.styleMask.insert(.resizable) }
        if window.contentMinSize != floor { window.contentMinSize = floor }
    }
}

/// The top of a settings pane: its scope is fixed (#2410).
private struct ScopeLine: View {
    let onEveryMachine: Bool

    var body: some View {
        Text(onEveryMachine ? UserScopeWords.yoursOnEveryMachine : UserScopeWords.thisMacOnly)
            .appText(.supporting).fontWeight(.semibold)
        .frame(maxWidth: 560, alignment: .leading)
        .padding(16)
    }
}

/// A form pane: one column, left-aligned, never stretched past 560, so a pane with one
/// picker keeps it beside its label in a window sized for Agent Configuration's list and detail.
private struct FormColumn<Content: View>: View {
    @Environment(AppModel.self) private var model
    @ViewBuilder var content: Content

    var body: some View {
        // With the flag on, at most 640 (#8585): it narrows with a window of 860.
        if model.flags.isOn(.settingsSharpened) {
            content
                .frame(maxWidth: SettingsWindow.sharpenedColumn)
                .frame(maxHeight: .infinity, alignment: .top)
        } else {
            content
                .frame(width: 560)
                .frame(maxHeight: .infinity, alignment: .top)
        }
    }
}

/// A pane of `PaperSettingsSection`s with the flag on (#8751): one column of at most 640 that
/// scrolls, with the pane's edge as a sheet has it.
struct PaperPaneColumn<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: Paper.Space.xxl) { content }
                .frame(maxWidth: SettingsWindow.sharpenedColumn, alignment: .leading)
                .padding(Paper.Space.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

// MARK: - The rail

/// One row for each pane (#1076). A pane with pages of its own lists them inside it, in a
/// `PageList` beside the page, so the rail stays the same length as runtimes and pages are added.
private struct SettingsRail: View {
    @Binding var pane: SettingsPane
    let shows: (SettingsPane) -> Bool
    let warning: (SettingsPane) -> String?

    var body: some View {
        // Scrolls (#1077): the rows are taller than a small window or large text leaves room for.
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(Array(SettingsScope.allCases.enumerated()), id: \.offset) { index, scope in
                    let panes = scope.panes.filter(shows)
                    if !panes.isEmpty {
                        Text(scope.title)
                            .appText(.fine).fontWeight(.semibold)
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 10)
                            .padding(.top, index > 0 ? 12 : 0)
                            .padding(.bottom, 2)
                            .accessibilityAddTraits(.isHeader)
                        ForEach(panes, id: \.self) { paneItem($0) }
                    }
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(width: 236)
        .frame(maxHeight: .infinity)
        .background(Paper.sidebar)
    }

    private func paneItem(_ each: SettingsPane) -> some View {
        let lit = pane == each
        let warns = warning(each)
        return RailButton(lit: lit, label: [each.title, warns].compactMap { $0 }.joined(separator: ", "),
                          selected: lit, action: { pane = each }) {
            HStack(spacing: 8) {
                Image(icon: each.symbol)
                    .frame(width: 20)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text(each.title).lineLimit(1)
                Spacer()
                if warns != nil {
                    Image(icon: "exclamationmark.triangle.fill")
                        .foregroundStyle(StateTint.failure.style(or: .secondary))
                        .accessibilityHidden(true)
                }
            }
        }
        .help(warns ?? "")
    }
}

/// A pane's own pages, in a column inside the pane beside the chosen page (#1076): Agent
/// Runtimes' runtimes, Agent Configuration's pages and the control plane's. Each line is a
/// `PageLine`.
struct PageList<Content: View>: View {
    /// As wide as the smallest window leaves beside the rail and a form pane (1,000 − 236 − 560,
    /// less the divider; #7268): room for the longest runtime's name and its status icon.
    static var width: CGFloat { 200 }

    @ViewBuilder var content: Content

    var body: some View {
        HStack(spacing: 0) {
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 2) { content }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(width: Self.width)
            .frame(maxHeight: .infinity)
            Divider()
        }
    }
}

/// One line of a `PageList`: the page's name, then what it has to say at the end of the
/// line (its count, a mark), which the label also says.
struct PageLine<Trailing: View>: View {
    let title: String
    let lit: Bool
    var label: String? = nil
    let action: () -> Void
    @ViewBuilder var trailing: Trailing

    var body: some View {
        RailButton(lit: lit, label: label ?? title, selected: lit, action: action) {
            HStack(spacing: 6) {
                Text(title).lineLimit(1)
                Spacer()
                trailing
            }
        }
        // A name longer than the column (a named runtime) ends in "…": the whole name on hover.
        .help(title)
    }
}

extension PageLine where Trailing == PageCount {
    init(title: String, lit: Bool, count: Int?, action: @escaping () -> Void) {
        self.init(title: title, lit: lit, label: title + (count.map { ", \($0)" } ?? ""), action: action) {
            PageCount(count: count)
        }
    }
}

/// A page's count at the end of its line.
struct PageCount: View {
    let count: Int?

    var body: some View {
        if let count {
            Text("\(count)").monospacedDigit()
                .foregroundStyle(.secondary)
        }
    }
}

/// Agent Runtimes' list (#1076): each runtime, with its status at the end of its line.
private struct RuntimePageList: View {
    @Environment(AppModel.self) private var model
    @Binding var runtimeID: String

    var body: some View {
        PageList {
            // Auto first: the runtime choice that is not a runtime (#2658, Story 3).
            PageLine(title: LevelWords.auto, lit: runtimeID == LevelWords.autoID,
                     action: { runtimeID = LevelWords.autoID }) {
                EmptyView()
            }
            ForEach(model.runtimes) { status in
                PageLine(title: status.runtime.name, lit: runtimeID == status.id,
                         action: { runtimeID = status.id }) {
                    RuntimeStatusIcon(availability: status.availability)
                }
            }
        }
    }
}

/// One line of the rail. The whole line is the button (memory: a tap on a card never fires),
/// drawn as every chosen row is when chosen (`PaperSelectionRow`, #8613): its words stay ink.
struct RailButton<Content: View>: View {
    let lit: Bool
    let label: String
    let selected: Bool
    let action: () -> Void
    @ViewBuilder var content: Content

    var body: some View {
        Button(action: action) {
            content
                .foregroundStyle(.primary)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background { if lit { PaperSelectionRow(inset: 0) } }
                .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.control))
        }
        .paperRowButton()
        // A button is already one element: `children: .ignore` would swap it for one
        // that cannot be pressed. No Text inside carries a label of its own (memory).
        .accessibilityLabel(label)
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
    }
}
